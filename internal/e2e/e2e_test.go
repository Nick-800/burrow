// Package e2e runs a real burrow server and client in-process against local
// backends.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/inspect"
	"github.com/Nick-800/burrow/internal/server"
)

type stack struct {
	addr string // server listen address
	base string // public base URL
}

func startStack(t *testing.T) *stack {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	base := "http://burrow.localhost:" + port
	s, err := server.New(server.Config{Domain: "burrow.localhost", PublicURL: base, Tokens: []string{"good"}})
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close(); _ = s.Close() })
	return &stack{addr: addr, base: base}
}

// tunnel starts a client for sub pointing at backend and returns its public URL.
func (s *stack) tunnel(t *testing.T, sub string, backend http.Handler) string {
	t.Helper()
	return s.tunnelWith(t, sub, backend, nil)
}

// tunnelWith is tunnel with a handler wrapper (e.g. inspect.Capture) on the client.
func (s *stack) tunnelWith(t *testing.T, sub string, backend http.Handler, wrap func(http.Handler) http.Handler) string {
	t.Helper()
	target := "127.0.0.1:1"
	if backend != nil {
		app := httptest.NewServer(backend)
		t.Cleanup(app.Close)
		target = strings.TrimPrefix(app.URL, "http://")
	}
	return s.tunnelTo(t, sub, target, wrap)
}

func (s *stack) tunnelTo(t *testing.T, sub, target string, wrap func(http.Handler) http.Handler) string {
	t.Helper()
	online := make(chan string, 4)
	c := client.New(client.Options{
		Server: s.base, ConnectTo: s.addr, Token: "good", Subdomain: sub, Target: target, Handler: wrap,
		OnEvent: func(e client.Event) {
			if e.Kind == client.Online {
				select {
				case online <- e.URL:
				default:
				}
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case u := <-online:
		return u
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel never came online")
		return ""
	}
}

// do sends req (whose URL is a public tunnel URL) to the server's real address.
func (s *stack) do(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	req.Host = req.URL.Host
	req.URL.Host = s.addr
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func echo() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.RequestURI(), body)
	})
}

func TestE2E_GetPost(t *testing.T) {
	s := startStack(t)
	u := s.tunnel(t, "myapp", echo())

	req, _ := http.NewRequest(http.MethodGet, u+"/a?b=1", nil)
	if got := readAll(t, s.do(t, req).Body); got != "GET /a?b=1 " {
		t.Fatalf("GET = %q", got)
	}
	req, _ = http.NewRequest(http.MethodPost, u+"/hook", strings.NewReader(`{"ok":true}`))
	if got := readAll(t, s.do(t, req).Body); got != `POST /hook {"ok":true}` {
		t.Fatalf("POST = %q", got)
	}
}

func TestE2E_LargeBody(t *testing.T) {
	s := startStack(t)
	u := s.tunnel(t, "big", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha256.New()
		n, _ := io.Copy(h, r.Body)
		_, _ = fmt.Fprintf(w, "%d %x", n, h.Sum(nil))
	}))
	payload := make([]byte, 5<<20)
	_, _ = rand.Read(payload)
	req, _ := http.NewRequest(http.MethodPost, u+"/upload", bytes.NewReader(payload))
	want := fmt.Sprintf("%d %x", len(payload), sha256.Sum256(payload))
	if got := readAll(t, s.do(t, req).Body); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestE2E_TwoTunnelsIsolated(t *testing.T) {
	s := startStack(t)
	ua := s.tunnel(t, "alpha", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "A") }))
	ub := s.tunnel(t, "bravo", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "B") }))
	for range 10 {
		ra, _ := http.NewRequest(http.MethodGet, ua+"/", nil)
		rb, _ := http.NewRequest(http.MethodGet, ub+"/", nil)
		if a, b := readAll(t, s.do(t, ra).Body), readAll(t, s.do(t, rb).Body); a != "A" || b != "B" {
			t.Fatalf("alpha=%q bravo=%q", a, b)
		}
	}
}

func TestE2E_SSEStreamsBeforeHandlerEnds(t *testing.T) {
	s := startStack(t)
	release := make(chan struct{})
	defer close(release)
	u := s.tunnel(t, "sse", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// not text/event-stream: ReverseProxy always flushes SSE, so use a type that
		// only streams if FlushInterval is -1
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	req, _ := http.NewRequest(http.MethodGet, u+"/events", nil)
	resp := s.do(t, req)
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case first := <-got:
		if first != "data: one\n\n" {
			t.Fatalf("first chunk = %q", first)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first event not delivered while handler still running (response buffered)")
	}
}

func TestE2E_LocalDown(t *testing.T) {
	s := startStack(t)
	u := s.tunnel(t, "down", nil)
	req, _ := http.NewRequest(http.MethodGet, u+"/", nil)
	resp := s.do(t, req)
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("X-Burrow-Error") != "local_down" {
		t.Fatalf("got %d %q", resp.StatusCode, resp.Header.Get("X-Burrow-Error"))
	}
}

func TestE2E_XForwardedFor(t *testing.T) {
	s := startStack(t)
	u := s.tunnel(t, "xff", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s|%s|%s", r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Forwarded-Host"), r.Header.Get("X-Forwarded-Proto"))
	}))
	req, _ := http.NewRequest(http.MethodGet, u+"/", nil)
	host := strings.TrimPrefix(u, "http://")
	if got, want := readAll(t, s.do(t, req).Body), "127.0.0.1|"+host+"|http"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestE2E_CaptureKeepsStreamingAndBodies(t *testing.T) {
	s := startStack(t)
	store := inspect.NewStore(10)
	release := make(chan struct{})
	defer close(release)
	payload := bytes.Repeat([]byte("x"), 3<<20)
	u := s.tunnelWith(t, "cap", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = w.Write(payload)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, "{}\n")
		w.(http.Flusher).Flush()
		<-release
	}), inspect.Capture(store, inspect.DefaultBodyCap))

	req, _ := http.NewRequest(http.MethodGet, u+"/big", nil)
	if got := readAll(t, s.do(t, req).Body); len(got) != len(payload) {
		t.Fatalf("big body through capture: %d bytes, want %d", len(got), len(payload))
	}

	req, _ = http.NewRequest(http.MethodGet, u+"/stream", nil)
	resp := s.do(t, req)
	got := make(chan string, 1)
	go func() {
		b := make([]byte, 8)
		n, _ := resp.Body.Read(b)
		got <- string(b[:n])
	}()
	select {
	case g := <-got:
		if g != "{}\n" {
			t.Fatalf("first chunk = %q", g)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("capture buffered a streaming response")
	}
}
