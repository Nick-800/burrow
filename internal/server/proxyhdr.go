package server

import (
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
)

// isTrusted reports whether addr (an IP, with or without port) is one of
// the trusted reverse proxies.
func isTrusted(addr string, trusted []netip.Prefix) bool {
	ip, err := netip.ParseAddr(hostOnly(addr))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// clientIP is the visitor's address. A trusted proxy's X-Forwarded-For is
// read from the right, skipping other trusted hops, so a visitor can't
// spoof it by sending their own header (the left-most entries).
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	remote := hostOnly(r.RemoteAddr)
	if !isTrusted(remote, trusted) {
		return remote
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	leftmost := remote
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		if !isTrusted(ip.String(), trusted) {
			return ip.String()
		}
		leftmost = ip.String()
	}
	return leftmost
}

// setForwarded fills the outgoing X-Forwarded-* headers. Behind a trusted
// proxy it keeps what the proxy said (chain, scheme, host) and appends the
// proxy's address; otherwise it replaces whatever the visitor sent.
func setForwarded(pr *httputil.ProxyRequest, trusted []netip.Prefix) {
	if !isTrusted(pr.In.RemoteAddr, trusted) {
		pr.SetXForwarded()
		return
	}
	if xff := pr.In.Header["X-Forwarded-For"]; len(xff) > 0 {
		pr.Out.Header.Set("X-Forwarded-For", strings.Join(xff, ", "))
	}
	pr.SetXForwarded()
	for _, h := range []string{"X-Forwarded-Proto", "X-Forwarded-Host"} {
		if v := pr.In.Header.Get(h); v != "" {
			pr.Out.Header.Set(h, v)
		}
	}
}
