package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/Nick-800/burrow/internal/protocol"
)

const testDomain = "burrow.localhost"

// startServer runs a Server on a loopback port and returns it with its address.
func startServer(t *testing.T, cfg Config) (*Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	if cfg.Domain == "" {
		cfg.Domain = testDomain
	}
	if cfg.PublicURL == "" {
		cfg.PublicURL = "http://" + cfg.Domain + ":" + port
	}
	if cfg.Tokens == nil {
		cfg.Tokens = []string{"good"}
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close(); _ = s.Close() })
	return s, addr
}

// dialRawClient upgrades a connection by hand, opens yamux and sends hello.
// It answers pings in the background.
func dialRawClient(t *testing.T, addr string, hello protocol.Msg) (*yamux.Session, protocol.Msg) {
	t.Helper()
	return dialRaw(t, addr, hello, true)
}

// dialRawClientSilent is dialRawClient for a client that never answers pings.
func dialRawClientSilent(t *testing.T, addr string, hello protocol.Msg) (*yamux.Session, protocol.Msg) {
	t.Helper()
	return dialRaw(t, addr, hello, false)
}

// dialRawVia is dialRawClient as if relayed by a proxy for visitor xff.
func dialRawVia(t *testing.T, addr, xff string, hello protocol.Msg) (*yamux.Session, protocol.Msg) {
	t.Helper()
	return dialRawHdr(t, addr, "X-Forwarded-For: "+xff+"\r\n", hello, true)
}

func dialRaw(t *testing.T, addr string, hello protocol.Msg, answerPings bool) (*yamux.Session, protocol.Msg) {
	t.Helper()
	return dialRawHdr(t, addr, "", hello, answerPings)
}

func dialRawHdr(t *testing.T, addr, extra string, hello protocol.Msg, answerPings bool) (*yamux.Session, protocol.Msg) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: %s\r\n%s\r\n",
		protocol.ConnectPath, testDomain, protocol.UpgradeToken, extra)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade status = %d", resp.StatusCode)
	}
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	sess, err := yamux.Client(bufConn{c, br}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	st, err := sess.Open()
	if err != nil {
		t.Fatal(err)
	}
	pc := protocol.NewConn(st)
	if hello.Type == "" {
		hello.Type = protocol.TypeHello
	}
	if hello.Version == 0 {
		hello.Version = protocol.Version
	}
	if err := pc.Send(hello); err != nil {
		t.Fatal(err)
	}
	reply, err := pc.Recv()
	if err != nil {
		t.Fatalf("recv reply: %v", err)
	}
	if !answerPings {
		return sess, reply
	}
	go func() { // answer pings so the session stays up
		for {
			m, err := pc.Recv()
			if err != nil {
				return
			}
			if m.Type == protocol.TypePing {
				_ = pc.Send(protocol.Msg{Type: protocol.TypePong})
			}
		}
	}()
	return sess, reply
}

// publicGet sends a request for host to the server at addr.
func publicGet(t *testing.T, addr, host, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestConnectRejectsBadToken(t *testing.T) {
	_, addr := startServer(t, Config{})
	sess, reply := dialRawClient(t, addr, protocol.Msg{Token: "nope", Subdomain: "myapp"})
	if reply.Type != protocol.TypeError || reply.Code != protocol.CodeBadToken {
		t.Fatalf("reply = %+v, want bad_token error", reply)
	}
	select {
	case <-sess.CloseChan():
	case <-time.After(3 * time.Second):
		t.Fatal("session not closed after bad token")
	}
}

func TestConnectRejectsBadVersion(t *testing.T) {
	_, addr := startServer(t, Config{})
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good", Version: 99})
	if reply.Code != protocol.CodeBadVersion {
		t.Fatalf("reply = %+v, want bad_version", reply)
	}
}

func TestConnectRejectsInvalidSubdomain(t *testing.T) {
	_, addr := startServer(t, Config{})
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "www"})
	if reply.Code != protocol.CodeInvalid {
		t.Fatalf("reply = %+v, want invalid_subdomain", reply)
	}
}

func TestConnectWelcome(t *testing.T) {
	_, addr := startServer(t, Config{})
	_, port, _ := net.SplitHostPort(addr)
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "MyApp"})
	if reply.Type != protocol.TypeWelcome {
		t.Fatalf("reply = %+v", reply)
	}
	if want := "http://myapp.burrow.localhost:" + port; reply.URL != want {
		t.Fatalf("url = %q, want %q", reply.URL, want)
	}
	if reply.Session == "" {
		t.Fatal("welcome must carry a session id")
	}
}

func TestConnectRandomSubdomain(t *testing.T) {
	_, addr := startServer(t, Config{})
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good"})
	if reply.Type != protocol.TypeWelcome || strings.Count(reply.URL, "-") != 2 {
		t.Fatalf("reply = %+v, want a random adjective-animal-NN name", reply)
	}
}

func TestConnectTakenByOtherToken(t *testing.T) {
	_, addr := startServer(t, Config{Tokens: []string{"good", "other"}})
	_, _ = dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "other", Subdomain: "myapp"})
	if reply.Code != protocol.CodeTaken {
		t.Fatalf("reply = %+v, want subdomain_taken", reply)
	}
}

func TestConnectRequiresUpgradeHeaders(t *testing.T) {
	_, addr := startServer(t, Config{})
	resp := publicGet(t, addr, testDomain, protocol.ConnectPath)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestHealth(t *testing.T) {
	_, addr := startServer(t, Config{})
	resp := publicGet(t, addr, testDomain, "/_burrow/health")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("health = %d %q", resp.StatusCode, body)
	}
}

func TestUnknownSubdomain404(t *testing.T) {
	_, addr := startServer(t, Config{})
	resp := publicGet(t, addr, "nobody.burrow.localhost", "/")
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("X-Burrow-Error") != "no_tunnel" {
		t.Fatalf("got %d %q", resp.StatusCode, resp.Header.Get("X-Burrow-Error"))
	}
}

func TestProxyThroughTunnel(t *testing.T) {
	_, addr := startServer(t, Config{})
	sess, _ := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	go func() {
		_ = http.Serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "host=%s path=%s xfh=%s", r.Host, r.URL.Path, r.Header.Get("X-Forwarded-Host"))
		}))
	}()
	resp := publicGet(t, addr, "myapp.burrow.localhost", "/hello")
	body, _ := io.ReadAll(resp.Body)
	want := "host=myapp.burrow.localhost path=/hello xfh=myapp.burrow.localhost"
	if resp.StatusCode != 200 || string(body) != want {
		t.Fatalf("got %d %q, want %q", resp.StatusCode, body, want)
	}
}

func TestGraceReturns502Reconnecting(t *testing.T) {
	_, addr := startServer(t, Config{})
	sess, _ := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	_ = sess.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp := publicGet(t, addr, "myapp.burrow.localhost", "/")
		if resp.StatusCode == http.StatusBadGateway && resp.Header.Get("X-Burrow-Error") == "reconnecting" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d %q, want 502 reconnecting", resp.StatusCode, resp.Header.Get("X-Burrow-Error"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSameTokenReplacesLiveSession(t *testing.T) {
	_, addr := startServer(t, Config{})
	old, _ := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	if reply.Type != protocol.TypeWelcome {
		t.Fatalf("reply = %+v, want welcome", reply)
	}
	select {
	case <-old.CloseChan():
	case <-time.After(3 * time.Second):
		t.Fatal("old session should be closed when replaced")
	}
}
