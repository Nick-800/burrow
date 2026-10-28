package server

import (
	"context"
	"testing"
	"time"
)

func TestDecideCert(t *testing.T) {
	s, err := New(Config{Domain: "burrow.example.com", Tokens: []string{"t"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	live := &Tunnel{Token: "t", Subdomain: "live-one"}
	gone := &Tunnel{Token: "t", Subdomain: "in-grace"}
	_, _ = s.reg.Claim(live, "")
	_, _ = s.reg.Claim(gone, "")
	s.reg.Release(gone)

	cases := []struct {
		name string
		ok   bool
	}{
		{"burrow.example.com", true},
		{"live-one.burrow.example.com", true},
		{"LIVE-ONE.burrow.example.com", true},
		{"in-grace.burrow.example.com", true},
		{"unknown.burrow.example.com", false},
		{"a.live-one.burrow.example.com", false},
		{"evil.com", false},
		{"burrow.example.com.evil.com", false},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, c := range cases {
		if err := s.decideCert(ctx, c.name); (err == nil) != c.ok {
			t.Errorf("decideCert(%q) = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestRedirectToHTTPS(t *testing.T) {
	cases := map[string]string{
		"http://myapp.burrow.example.com/a?b=1":  "https://myapp.burrow.example.com/a?b=1",
		"http://burrow.example.com:80/_burrow/x": "https://burrow.example.com/_burrow/x",
	}
	for in, want := range cases {
		if got := httpsURL(in); got != want {
			t.Errorf("httpsURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListenPort(t *testing.T) {
	cases := map[string]int{":443": 443, "0.0.0.0:8443": 8443, "[::]:80": 80, "127.0.0.1:18081": 18081, "": 0, "nonsense": 0}
	for in, want := range cases {
		if got := listenPort(in); got != want {
			t.Errorf("listenPort(%q) = %d, want %d", in, got, want)
		}
	}
}
