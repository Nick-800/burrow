package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/caddyserver/certmagic"
	"go.uber.org/zap"
)

// AutoTLS configures `--tls auto`.
type AutoTLS struct {
	HTTPSAddr string // usually :443
	HTTPAddr  string // usually :80, for ACME HTTP-01 and redirects
	CertDir   string
	Email     string
	CA        string // ACME directory; Let's Encrypt production by default
}

// decideCert allows certificates only for the apex and for subdomains that
// currently have a tunnel (live or in grace), so strangers can't make the
// server request certificates for arbitrary names.
func (s *Server) decideCert(_ context.Context, name string) error {
	sub, isApex, ok := subdomainFromHost(name, s.domain)
	switch {
	case !ok:
		return fmt.Errorf("%s is not under %s", name, s.domain)
	case isApex:
		return nil
	}
	if _, st := s.reg.Lookup(sub); st == StateNone {
		return fmt.Errorf("no tunnel at %s", name)
	}
	return nil
}

// listenPort is the port of a listen address, or 0.
func listenPort(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		return 0
	}
	return n
}

// httpsURL rewrites an http:// URL to https:// without an explicit port 80.
func httpsURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme = "https"
	if h, p, err := net.SplitHostPort(u.Host); err == nil && p == "80" {
		u.Host = h
	}
	return u.String()
}

// ServeAutoTLS serves s on HTTPSAddr with on-demand Let's Encrypt
// certificates and runs HTTPAddr for ACME challenges and redirects. It
// returns when ctx ends (after draining) or a listener fails.
func (s *Server) ServeAutoTLS(ctx context.Context, o AutoTLS) error {
	if o.CA == "" {
		o.CA = certmagic.LetsEncryptProductionCA
	}
	zlog := zap.New(newSlogCore(s.log))
	var cfg *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return cfg, nil },
		Logger:           zlog,
	})
	cfg = certmagic.New(cache, certmagic.Config{
		Storage:  &certmagic.FileStorage{Path: o.CertDir},
		OnDemand: &certmagic.OnDemandConfig{DecisionFunc: s.decideCert},
		Logger:   zlog,
	})
	issuer := certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{
		CA: o.CA, Email: o.Email, Agreed: true, Logger: zlog,
		// certmagic checks these ports for a running challenge server (us)
		// before trying to start its own; tell it where we really listen.
		AltTLSALPNPort: listenPort(o.HTTPSAddr), AltHTTPPort: listenPort(o.HTTPAddr),
	})
	cfg.Issuers = []certmagic.Issuer{issuer}

	tlsCfg := cfg.TLSConfig()
	tlsCfg.NextProtos = append([]string{"h2", "http/1.1"}, tlsCfg.NextProtos...)
	tlsCfg.MinVersion = tls.VersionTLS12

	httpsSrv := &http.Server{
		Addr: o.HTTPSAddr, Handler: s.Handler(), TLSConfig: tlsCfg,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, ErrorLog: s.errLog,
	}
	redirect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpsURL("http://"+r.Host+r.URL.RequestURI()), http.StatusMovedPermanently)
	})
	httpSrv := &http.Server{
		Addr: o.HTTPAddr, Handler: issuer.HTTPChallengeHandler(redirect),
		ReadHeaderTimeout: 10 * time.Second, ErrorLog: s.errLog,
	}

	errc := make(chan error, 2)
	go func() { errc <- httpsSrv.ListenAndServeTLS("", "") }()
	go func() { errc <- httpSrv.ListenAndServe() }()
	s.log.Info("burrow server listening", "https", o.HTTPSAddr, "http", o.HTTPAddr, "certs", o.CertDir, "ca", o.CA)

	var err error
	select {
	case err = <-errc:
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(sctx)
	_ = httpsSrv.Shutdown(sctx)
	cache.Stop()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}
