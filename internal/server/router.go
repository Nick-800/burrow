package server

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/Nick-800/burrow/internal/pages"
	"github.com/Nick-800/burrow/internal/protocol"
)

// subdomainFromHost splits a Host header into the tunnel subdomain. isApex is
// true for the bare domain; ok is false for hosts that aren't ours or have
// more than one label below the domain.
func subdomainFromHost(host, domain string) (sub string, isApex, ok bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == domain {
		return "", true, true
	}
	sub, found := strings.CutSuffix(host, "."+domain)
	if !found || sub == "" || strings.Contains(sub, ".") {
		return "", false, false
	}
	return sub, false, true
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	sub, isApex, ok := subdomainFromHost(r.Host, s.domain)
	switch {
	case !ok:
		pages.NoTunnel(w, r.Host)
	case isApex:
		s.serveApex(w, r)
	default:
		s.serveTunnel(w, r, sub)
	}
}

func (s *Server) serveApex(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case protocol.ConnectPath:
		s.handleConnect(w, r)
	case "/_burrow/health":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	default:
		pages.NoTunnel(w, r.Host)
	}
}

func (s *Server) serveTunnel(w http.ResponseWriter, r *http.Request, sub string) {
	t, state := s.reg.Lookup(sub)
	switch state {
	case StateNone:
		pages.NoTunnel(w, r.Host)
		return
	case StateGrace:
		pages.Reconnecting(w)
		return
	}
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	default:
		pages.Busy(w)
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: "tunnel"})
			pr.Out.Host = pr.In.Host
			setForwarded(pr, s.cfg.TrustedProxies)
		},
		Transport:     t.rt,
		FlushInterval: -1,
		ErrorLog:      s.errLog,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.log.Debug("tunnel round trip failed", "sub", sub, "err", err)
			pages.Reconnecting(w)
		},
	}
	rp.ServeHTTP(w, r)
}
