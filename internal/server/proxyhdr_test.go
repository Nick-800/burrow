package server

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/Nick-800/burrow/internal/protocol"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		remote, xff, want string
	}{
		{"203.0.113.5:4000", "1.1.1.1", "203.0.113.5"},       // untrusted peer: XFF ignored
		{"127.0.0.1:4000", "", "127.0.0.1"},                  // trusted, no XFF
		{"127.0.0.1:4000", "1.2.3.4", "1.2.3.4"},             // one proxy
		{"127.0.0.1:4000", "1.2.3.4, 10.0.0.1", "1.2.3.4"},   // chain through trusted hops
		{"127.0.0.1:4000", "6.6.6.6, 1.2.3.4", "1.2.3.4"},    // spoofed left-most entry ignored
		{"127.0.0.1:4000", "garbage, 1.2.3.4", "1.2.3.4"},    // bad entries skipped from the right
		{"127.0.0.1:4000", "10.0.0.2, 10.0.0.1", "10.0.0.2"}, // all trusted: left-most
		{"[::1]:4000", "1.2.3.4", "::1"},                     // ::1 not in the trusted list
	}
	for _, c := range cases {
		r := &http.Request{RemoteAddr: c.remote, Header: http.Header{}}
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r, trusted); got != c.want {
			t.Errorf("remote=%s xff=%q: got %q, want %q", c.remote, c.xff, got, c.want)
		}
	}
}

func TestRateLimitKeysOnForwardedIP(t *testing.T) {
	_, addr := startServer(t, Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}})
	for range 5 {
		_, reply := dialRawVia(t, addr, "198.51.100.1", protocol.Msg{Token: "nope"})
		if reply.Code != protocol.CodeBadToken {
			t.Fatalf("reply = %+v", reply)
		}
	}
	if _, reply := dialRawVia(t, addr, "198.51.100.1", protocol.Msg{Token: "good"}); reply.Code != protocol.CodeRateLimited {
		t.Fatalf("same forwarded IP should be limited: %+v", reply)
	}
	if _, reply := dialRawVia(t, addr, "198.51.100.2", protocol.Msg{Token: "good"}); reply.Type != protocol.TypeWelcome {
		t.Fatalf("a different visitor behind the same proxy must not be limited: %+v", reply)
	}
}
