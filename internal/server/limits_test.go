package server

import (
	"testing"
	"time"

	"github.com/Nick-800/burrow/internal/protocol"
)

func TestAuthLimiter(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)}
	l := newAuthLimiter(5, time.Minute, clk.Now)
	for i := range 5 {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("attempt %d blocked too early", i+1)
		}
		l.Fail("1.2.3.4")
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("6th attempt after 5 failures should be blocked")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("other IPs are unaffected")
	}
	clk.Add(61 * time.Second)
	if !l.Allow("1.2.3.4") {
		t.Fatal("block should lift after the window")
	}
}

func TestConnectRateLimited(t *testing.T) {
	_, addr := startServer(t, Config{})
	for range 5 {
		_, reply := dialRawClient(t, addr, protocol.Msg{Token: "nope"})
		if reply.Code != protocol.CodeBadToken {
			t.Fatalf("reply = %+v", reply)
		}
	}
	_, reply := dialRawClient(t, addr, protocol.Msg{Token: "good"})
	if reply.Code != protocol.CodeRateLimited {
		t.Fatalf("after 5 failures even a good token gets %+v, want rate_limited", reply)
	}
}

func TestBlackholedClientIsDetected(t *testing.T) {
	s, addr := startServer(t, Config{PingInterval: 50 * time.Millisecond})
	_, reply := dialRawClientSilent(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"})
	if reply.Type != protocol.TypeWelcome {
		t.Fatalf("reply = %+v", reply)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, st := s.reg.Lookup("myapp"); st == StateGrace {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server never noticed the client stopped answering pings")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, reply := dialRawClient(t, addr, protocol.Msg{Token: "good", Subdomain: "myapp"}); reply.Type != protocol.TypeWelcome {
		t.Fatalf("reclaim after dead peer: %+v", reply)
	}
}
