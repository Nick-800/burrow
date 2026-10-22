package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// connTracker remembers the raw connections a client makes.
type connTracker struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (c *connTracker) hook(conn net.Conn) net.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conns = append(c.conns, conn)
	return conn
}

func (c *connTracker) last() net.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conns[len(c.conns)-1]
}

func events(t *testing.T, opts *Options) <-chan Event {
	t.Helper()
	ch := make(chan Event, 32)
	opts.OnEvent = func(e Event) { ch <- e }
	return ch
}

func waitEvent(t *testing.T, ch <-chan Event, kind EventKind) Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-ch:
			if e.Kind == kind && e.RTT == 0 {
				return e
			}
		case <-deadline:
			t.Fatalf("no %v event", kind)
		}
	}
}

func TestReconnectKeepsURL(t *testing.T) {
	addr, base := stack(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("up")) }))
	defer app.Close()
	var tr connTracker
	opts := Options{Server: base, ConnectTo: addr, Token: "good", Target: strings.TrimPrefix(app.URL, "http://"), dialHook: tr.hook}
	ev := events(t, &opts)
	c := New(opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Run(ctx) }()

	first := waitEvent(t, ev, Online).URL
	_ = tr.last().Close() // network drop
	if e := waitEvent(t, ev, Reconnecting); e.Attempt != 1 {
		t.Fatalf("attempt = %d", e.Attempt)
	}
	if again := waitEvent(t, ev, Online).URL; again != first {
		t.Fatalf("URL changed after reconnect: %q → %q (random names must be kept)", first, again)
	}
	if _, body := get(t, addr, first+"/"); body != "up" {
		t.Fatalf("after reconnect body = %q", body)
	}
}

func TestRestartReclaimsImmediately(t *testing.T) {
	addr, base := stack(t)
	optsA := Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp", Target: "127.0.0.1:1"}
	evA := events(t, &optsA)
	a := New(optsA)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	doneA := make(chan error, 1)
	go func() { doneA <- a.Run(ctx) }()
	waitEvent(t, evA, Online)

	b, _ := runClient(t, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "myapp", Target: "127.0.0.1:1"})
	if !strings.Contains(b.URL(), "myapp.") {
		t.Fatalf("B URL = %q", b.URL())
	}
	waitEvent(t, evA, Replaced)
	select {
	case err := <-doneA:
		var re *RemoteError
		if !errors.As(err, &re) || re.Code != "replaced" {
			t.Fatalf("A returned %v, want replaced", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replaced client must stop, not reconnect")
	}
}

func TestPreferredSubdomainFallsBackWhenTaken(t *testing.T) {
	addr, base := stack(t, "good", "other")
	runClient(t, Options{Server: base, ConnectTo: addr, Token: "other", Subdomain: "taken-name", Target: "127.0.0.1:1"})
	c, _ := runClient(t, Options{Server: base, ConnectTo: addr, Token: "good", Subdomain: "taken-name", PreferSubdomain: true, Target: "127.0.0.1:1"})
	if strings.Contains(c.URL(), "taken-name") || c.Subdomain() == "" || strings.Count(c.Subdomain(), "-") != 2 {
		t.Fatalf("want a random name, got URL %q sub %q", c.URL(), c.Subdomain())
	}
}

func TestFirstConnectRetriesWhenServerDown(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	opts := Options{Server: "http://burrow.localhost", ConnectTo: addr, Token: "good", Target: "127.0.0.1:1"}
	ev := events(t, &opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = New(opts).Run(ctx) }()
	waitEvent(t, ev, Reconnecting)
}

func TestBadServerURLEmitsOffline(t *testing.T) {
	opts := Options{Server: "burrow.example.com", Token: "x", Target: "127.0.0.1:1"}
	ev := events(t, &opts)
	if err := New(opts).Run(context.Background()); err == nil {
		t.Fatal("want error")
	}
	if e := waitEvent(t, ev, Offline); e.Err == nil {
		t.Fatal("Offline event should carry the error")
	}
}

// blackhole makes a conn go silent: reads block until close, writes vanish.
type blackhole struct {
	net.Conn
	mu     sync.Mutex
	silent bool
	closed chan struct{}
}

func (b *blackhole) Read(p []byte) (int, error) {
	n, err := b.Conn.Read(p)
	b.mu.Lock()
	silent := b.silent
	b.mu.Unlock()
	if silent {
		<-b.closed
		return 0, net.ErrClosed
	}
	return n, err
}

func (b *blackhole) Write(p []byte) (int, error) {
	b.mu.Lock()
	silent := b.silent
	b.mu.Unlock()
	if silent {
		return len(p), nil
	}
	return b.Conn.Write(p)
}

func (b *blackhole) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return b.Conn.Close()
}

func TestClientDetectsDeadServer(t *testing.T) {
	addr, base := stack(t)
	var mu sync.Mutex
	var first *blackhole
	opts := Options{
		Server: base, ConnectTo: addr, Token: "good", Target: "127.0.0.1:1", pingInterval: 50 * time.Millisecond,
		dialHook: func(c net.Conn) net.Conn {
			mu.Lock()
			defer mu.Unlock()
			b := &blackhole{Conn: c, closed: make(chan struct{})}
			if first == nil {
				first = b
			}
			return b
		},
	}
	ev := events(t, &opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = New(opts).Run(ctx) }()
	waitEvent(t, ev, Online)
	mu.Lock()
	first.mu.Lock()
	first.silent = true // laptop went to sleep: the connection is half-open
	first.mu.Unlock()
	mu.Unlock()
	waitEvent(t, ev, Reconnecting)
	waitEvent(t, ev, Online)
}
