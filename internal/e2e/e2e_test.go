// Package e2e runs a real burrow server and client in-process against local
// backends.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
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
	hs   *http.Server
	srv  *server.Server
}

func startStack(t *testing.T) *stack {
	t.Helper()
	return startStackWith(t, server.Config{})
}

func startStackWith(t *testing.T, cfg server.Config) *stack {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	base := "http://burrow.localhost:" + port
	cfg.Domain, cfg.Tokens = "burrow.localhost", []string{"good"}
	if cfg.PublicURL == "" {
		cfg.PublicURL = base
	}
	s, err := server.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close(); _ = s.Close() })
	return &stack{addr: addr, base: base, hs: hs, srv: s}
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
	u, _ := s.tunnelEvents(t, sub, target, wrap)
	return u
}

// tunnelEvents is tunnelTo that also returns every client event after Online.
func (s *stack) tunnelEvents(t *testing.T, sub, target string, wrap func(http.Handler) http.Handler) (string, <-chan client.Event) {
	t.Helper()
	online := make(chan string, 4)
	all := make(chan client.Event, 64)
	c := client.New(client.Options{
		Server: s.base, ConnectTo: s.addr, Token: "good", Subdomain: sub, Target: target, Handler: wrap,
		OnEvent: func(e client.Event) {
			select {
			case all <- e:
			default:
			}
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
		return u, all
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel never came online")
		return "", nil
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

func TestE2E_StreamLimit503(t *testing.T) {
	s := startStackWith(t, server.Config{MaxStreamsPerTunnel: 2})
	release := make(chan struct{})
	started := make(chan struct{}, 3)
	u := s.tunnel(t, "busy", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
	}))
	codes := make(chan int, 3)
	for range 2 {
		go func() {
			req, _ := http.NewRequest(http.MethodGet, u+"/", nil)
			codes <- s.do(t, req).StatusCode
		}()
	}
	<-started
	<-started
	req, _ := http.NewRequest(http.MethodGet, u+"/", nil)
	resp := s.do(t, req)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("X-Burrow-Error") != "busy" {
		t.Fatalf("3rd concurrent request: %d %q, want 503 busy", resp.StatusCode, resp.Header.Get("X-Burrow-Error"))
	}
	close(release)
	for range 2 {
		if c := <-codes; c != 200 {
			t.Fatalf("held request finished with %d", c)
		}
	}
	req, _ = http.NewRequest(http.MethodGet, u+"/", nil)
	if c := s.do(t, req).StatusCode; c != 200 {
		t.Fatalf("after release: %d, slots should be freed", c)
	}
}

// wsEcho is a backend that upgrades and echoes bytes back.
func wsEcho() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "want upgrade", 400)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = brw.Flush()
		_, _ = io.Copy(conn, brw)
	})
}

// checkWSEcho upgrades u (a public tunnel URL) via addr and checks the echo.
func checkWSEcho(t *testing.T, addr, u string) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	host := u[strings.Index(u, "://")+3:]
	_, _ = fmt.Fprintf(conn, "GET /socket HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", host)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("upgrade through tunnel: %v %v", resp, err)
	}
	for _, msg := range []string{"hello", "again"} {
		_, _ = io.WriteString(conn, msg)
		buf := make([]byte, len(msg))
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.ReadFull(br, buf); err != nil || string(buf) != msg {
			t.Fatalf("echo %q = %q, %v", msg, buf, err)
		}
	}
}

func TestE2E_WebSocketEcho(t *testing.T) {
	s := startStack(t)
	checkWSEcho(t, s.addr, s.tunnel(t, "wsecho", wsEcho()))
}

// TestE2E_BehindProxy puts a TLS-terminating-style reverse proxy (it says
// X-Forwarded-Proto: https) in front of a server that trusts it.
func TestE2E_BehindProxy(t *testing.T) {
	s := startStackWith(t, server.Config{
		PublicURL:      "https://burrow.localhost",
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	})
	front := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(&url.URL{Scheme: "http", Host: s.addr})
		pr.Out.Host = pr.In.Host
		pr.Out.Header["X-Forwarded-For"] = pr.In.Header["X-Forwarded-For"] // like nginx's $proxy_add_x_forwarded_for
		pr.SetXForwarded()
		pr.Out.Header.Set("X-Forwarded-Proto", "https")
	}})
	defer front.Close()
	via := &stack{addr: strings.TrimPrefix(front.URL, "http://"), base: s.base}

	u := via.tunnel(t, "behind", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			wsEcho().ServeHTTP(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, "%s|%s|%s", r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Forwarded-Host"), r.Header.Get("X-Forwarded-Proto"))
	}))
	if u != "https://behind.burrow.localhost" {
		t.Fatalf("welcome URL = %q, want the --public-url scheme", u)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://behind.burrow.localhost/", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	got := readAll(t, via.do(t, req).Body)
	xff, rest, _ := strings.Cut(got, "|")
	if !strings.HasPrefix(xff, "203.0.113.9, ") || rest != "behind.burrow.localhost|https" {
		t.Fatalf("backend saw %q; want the visitor's XFF chain kept and proto https", got)
	}
	checkWSEcho(t, via.addr, "http://behind.burrow.localhost")
}

func TestE2E_UntrustedXFFIsReplaced(t *testing.T) {
	s := startStack(t)
	u := s.tunnel(t, "spoof", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Header.Get("X-Forwarded-For")+"|"+r.Header.Get("X-Forwarded-Proto"))
	}))
	req, _ := http.NewRequest(http.MethodGet, u+"/", nil)
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := readAll(t, s.do(t, req).Body); got != "127.0.0.1|http" {
		t.Fatalf("untrusted peer's forwarded headers must be replaced, backend saw %q", got)
	}
}

func TestE2E_ShutdownDrains(t *testing.T) {
	s := startStack(t)
	inHandler := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inHandler)
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "finished")
	}))
	defer slow.Close()
	su, sevents := s.tunnelEvents(t, "slow", strings.TrimPrefix(slow.URL, "http://"), nil)
	got := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, su+"/", nil)
		resp := s.do(t, req)
		got <- fmt.Sprintf("%d %s", resp.StatusCode, readAll(t, resp.Body))
	}()
	<-inHandler
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.hs.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	s.srv.Shutdown()
	if r := <-got; r != "200 finished" {
		t.Fatalf("in-flight request: %q", r)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case e := <-sevents:
			switch e.Kind {
			case client.Reconnecting:
				return
			case client.Offline, client.Replaced:
				t.Fatalf("server shutdown should make clients reconnect, got %v (%v)", e.Kind, e.Err)
			}
		case <-deadline:
			t.Fatal("client never noticed the shutdown")
		}
	}
}
