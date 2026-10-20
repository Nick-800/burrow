package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Nick-800/burrow/internal/server"
)

// stack runs a burrow server on loopback and returns its address and base URL.
func stack(t *testing.T, tokens ...string) (addr, base string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr = ln.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	base = "http://burrow.localhost:" + port
	if len(tokens) == 0 {
		tokens = []string{"good"}
	}
	s, err := server.New(server.Config{Domain: "burrow.localhost", PublicURL: base, Tokens: tokens})
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close(); _ = s.Close() })
	return addr, base
}

// runClient starts a client and waits for it to come online.
func runClient(t *testing.T, opts Options) (*Client, <-chan error) {
	t.Helper()
	online := make(chan Event, 8)
	opts.OnEvent = func(e Event) { online <- e }
	c := New(opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case e := <-online:
		if e.Kind != Online {
			t.Fatalf("first event = %+v, want Online", e)
		}
	case err := <-done:
		done <- err
		return c, done
	case <-time.After(5 * time.Second):
		t.Fatal("client never came online")
	}
	return c, done
}

func get(t *testing.T, addr, rawURL string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, rawURL, nil)
	host := req.URL.Host
	req.URL.Host = addr
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestClientGetsURL(t *testing.T) {
	addr, base := stack(t)
	c, _ := runClient(t, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp", Target: "127.0.0.1:1"})
	if want := strings.Replace(base, "burrow.", "myapp.burrow.", 1); c.URL() != want {
		t.Fatalf("URL = %q, want %q", c.URL(), want)
	}
}

func TestClientBadTokenReturnsRemoteError(t *testing.T) {
	addr, base := stack(t)
	c := New(Options{Server: base, ConnectTo: addr, Token: "nope", Target: "127.0.0.1:1"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := c.Run(ctx)
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != "bad_token" {
		t.Fatalf("err = %v, want RemoteError bad_token", err)
	}
}

func TestClientProxiesToLocal(t *testing.T) {
	addr, base := stack(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s %s host=%s xfh=%s", r.Method, r.URL.Path, r.Host, r.Header.Get("X-Forwarded-Host"))
	}))
	defer app.Close()
	c, _ := runClient(t, Options{
		Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp",
		Target: strings.TrimPrefix(app.URL, "http://"),
	})
	resp, body := get(t, addr, c.URL()+"/hi")
	host := strings.TrimPrefix(c.URL(), "http://")
	if want := "GET /hi host=" + host + " xfh=" + host; resp.StatusCode != 200 || body != want {
		t.Fatalf("got %d %q, want %q", resp.StatusCode, body, want)
	}
}

func TestClientHostHeaderRewrite(t *testing.T) {
	addr, base := stack(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Host)
	}))
	defer app.Close()
	target := strings.TrimPrefix(app.URL, "http://")
	c, _ := runClient(t, Options{
		Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp",
		Target: target, HostHeader: "rewrite",
	})
	if _, body := get(t, addr, c.URL()+"/"); body != target {
		t.Fatalf("Host seen by app = %q, want %q", body, target)
	}
}

func TestLocalProxyDown502(t *testing.T) {
	addr, base := stack(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	target := ln.Addr().String()
	_ = ln.Close()
	c, _ := runClient(t, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp", Target: target})
	resp, body := get(t, addr, c.URL()+"/")
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("X-Burrow-Error") != "local_down" {
		t.Fatalf("got %d %q", resp.StatusCode, resp.Header.Get("X-Burrow-Error"))
	}
	if !strings.Contains(body, "nothing listening on") || !strings.Contains(body, target) {
		t.Fatalf("body = %q", body)
	}
}

func TestHandlerIsTheLocalChain(t *testing.T) {
	wrapped := false
	c := New(Options{Target: "127.0.0.1:1", Handler: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { wrapped = true; next.ServeHTTP(w, r) })
	}})
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !wrapped || rec.Code != http.StatusBadGateway || rec.Header().Get("X-Burrow-Error") != "local_down" {
		t.Fatalf("wrapped=%v code=%d err=%q", wrapped, rec.Code, rec.Header().Get("X-Burrow-Error"))
	}
}

func TestProbeChecksTokenWithoutClaiming(t *testing.T) {
	addr, base := stack(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Probe(ctx, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp"}); err != nil {
		t.Fatalf("probe with good token: %v", err)
	}
	var re *RemoteError
	if err := Probe(ctx, Options{Server: base, ConnectTo: addr, Token: "nope"}); !errors.As(err, &re) || re.Code != "bad_token" {
		t.Fatalf("probe with bad token: %v", err)
	}
	// the probe must not have reserved anything
	c, _ := runClient(t, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp", Target: "127.0.0.1:1"})
	if !strings.Contains(c.URL(), "myapp.") {
		t.Fatalf("URL = %q", c.URL())
	}
}
