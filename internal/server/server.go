// Package server implements the public side of a burrow tunnel.
package server

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/Nick-800/burrow/internal/protocol"
)

// Config holds server settings. Zero values get the spec's defaults.
type Config struct {
	Domain              string   // apex, e.g. burrow.example.com
	PublicURL           string   // base for tunnel URLs, e.g. https://burrow.example.com
	Tokens              []string // accepted client tokens
	Grace               time.Duration
	MaxTunnelsPerToken  int
	MaxStreamsPerTunnel int
	PingInterval        time.Duration
	// TrustedProxies are the reverse proxies (nginx, Caddy) allowed to tell
	// us the visitor's address and scheme via X-Forwarded-*.
	TrustedProxies []netip.Prefix
	Logger         *slog.Logger
}

func (c *Config) withDefaults() {
	if c.Grace == 0 {
		c.Grace = 60 * time.Second
	}
	if c.MaxTunnelsPerToken == 0 {
		c.MaxTunnelsPerToken = 5
	}
	if c.MaxStreamsPerTunnel == 0 {
		c.MaxStreamsPerTunnel = 100
	}
	if c.PingInterval == 0 {
		c.PingInterval = 15 * time.Second
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.DiscardHandler)
	}
}

// Server routes public requests to connected clients.
type Server struct {
	cfg    Config
	domain string
	public *url.URL
	reg    *Registry
	auth   *authLimiter
	log    *slog.Logger
	errLog *log.Logger

	mu       sync.Mutex
	closed   bool
	sessions map[*yamux.Session]struct{}
	stop     chan struct{}
}

// New validates cfg and returns a ready Server.
func New(cfg Config) (*Server, error) {
	cfg.withDefaults()
	domain := strings.ToLower(strings.TrimSuffix(cfg.Domain, "."))
	if domain == "" {
		return nil, errors.New("server: domain is required")
	}
	if len(cfg.Tokens) == 0 {
		return nil, errors.New("server: at least one token is required")
	}
	if cfg.PublicURL == "" {
		cfg.PublicURL = "https://" + domain
	}
	pub, err := url.Parse(cfg.PublicURL)
	if err != nil || (pub.Scheme != "http" && pub.Scheme != "https") || pub.Host == "" {
		return nil, fmt.Errorf("server: bad public URL %q", cfg.PublicURL)
	}
	s := &Server{
		cfg:      cfg,
		domain:   domain,
		public:   pub,
		reg:      NewRegistry(time.Now, cfg.Grace, cfg.MaxTunnelsPerToken),
		auth:     newAuthLimiter(5, time.Minute, time.Now),
		log:      cfg.Logger,
		errLog:   slog.NewLogLogger(cfg.Logger.Handler(), slog.LevelDebug),
		sessions: map[*yamux.Session]struct{}{},
		stop:     make(chan struct{}),
	}
	go s.sweepLoop()
	return s, nil
}

// Handler serves the apex (health, connect) and every tunnel subdomain.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

// Close drops every client session and stops background work.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.stop)
	sessions := make([]*yamux.Session, 0, len(s.sessions))
	for sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	for _, sess := range sessions {
		_ = sess.Close()
	}
	return nil
}

// Shutdown tells every connected client the server is going away (they
// reconnect with backoff) and then closes. Call it after the public
// http.Server's Shutdown has drained in-flight requests.
func (s *Server) Shutdown() {
	for _, t := range s.reg.Live() {
		t.Close(protocol.CodeShuttingDown, "server is restarting")
	}
	_ = s.Close()
}

// tunnelURL builds the public URL for sub from the configured base.
func (s *Server) tunnelURL(sub string) string {
	u := *s.public
	u.Host = sub + "." + u.Host
	u.Path = ""
	return u.String()
}

func (s *Server) track(sess *yamux.Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.sessions[sess] = struct{}{}
	return true
}

func (s *Server) untrack(sess *yamux.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sess)
}

func (s *Server) sweepLoop() {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.reg.Sweep()
		}
	}
}
