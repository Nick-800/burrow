package server

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/Nick-800/burrow/internal/names"
	"github.com/Nick-800/burrow/internal/protocol"
)

const helloTimeout = 10 * time.Second

// bufConn reads through the bufio.Reader left over from Hijack so bytes the
// client sent right after the upgrade aren't lost.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func isUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), protocol.UpgradeToken) {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if !isUpgrade(r) {
		http.Error(w, "burrow: expected Upgrade: "+protocol.UpgradeToken, http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "burrow: connection can't be upgraded", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		s.log.Warn("hijack failed", "err", err)
		return
	}
	_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + protocol.UpgradeToken + "\r\nConnection: Upgrade\r\n\r\n")
	if err := brw.Flush(); err != nil {
		_ = conn.Close()
		return
	}
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.MaxStreamWindowSize = 1 << 20
	cfg.LogOutput = io.Discard
	sess, err := yamux.Server(bufConn{conn, brw.Reader}, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	if !s.track(sess) {
		_ = sess.Close()
		return
	}
	defer s.untrack(sess)
	s.runSession(sess, clientIP(r, s.cfg.TrustedProxies))
}

// control bundles a session's control stream.
type control struct {
	sess   *yamux.Session
	stream net.Conn
	pc     *protocol.Conn
}

// reject sends an error, lets it reach the client, then closes the session.
func (c *control) reject(code, msg string) {
	_ = c.pc.Send(protocol.Msg{Type: protocol.TypeError, Code: code, Message: msg})
	c.closeGently()
}

// closeGently closes the control stream, gives queued frames a moment to
// reach the client, then closes the session.
func (c *control) closeGently() {
	_ = c.stream.Close()
	select {
	case <-c.sess.CloseChan():
	case <-time.After(time.Second):
	}
	_ = c.sess.Close()
}

func (s *Server) runSession(sess *yamux.Session, remote string) {
	ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
	stream, err := sess.AcceptStreamWithContext(ctx)
	cancel()
	if err != nil {
		_ = sess.Close()
		return
	}
	c := &control{sess: sess, stream: stream, pc: protocol.NewConn(stream)}
	_ = stream.SetReadDeadline(time.Now().Add(helloTimeout))
	hello, err := c.pc.Recv()
	_ = stream.SetReadDeadline(time.Time{})
	if err != nil || hello.Type != protocol.TypeHello {
		_ = sess.Close()
		return
	}
	log := s.log.With("remote", remote)

	if hello.Version != protocol.Version {
		c.reject(protocol.CodeBadVersion, "this server speaks protocol version 1")
		return
	}
	ip := remote
	if !s.auth.Allow(ip) {
		log.Warn("rejected client", "reason", "too many failed logins")
		c.reject(protocol.CodeRateLimited, "too many failed logins; try again in a minute")
		return
	}
	if !s.validToken(hello.Token) {
		s.auth.Fail(ip)
		log.Info("rejected client", "reason", "bad token")
		c.reject(protocol.CodeBadToken, "token not accepted")
		return
	}

	if hello.Probe {
		_ = c.pc.Send(protocol.Msg{Type: protocol.TypeWelcome})
		c.closeGently()
		return
	}

	t := &Tunnel{Token: hello.Token, slots: make(chan struct{}, s.cfg.MaxStreamsPerTunnel)}
	t.Open = func(context.Context) (net.Conn, error) { return sess.Open() }
	t.Close = func(code, msg string) { c.reject(code, msg) }
	t.rt = &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return t.Open(ctx) },
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
	}

	replaced, err := s.claim(t, hello)
	if err != nil {
		code, msg := protocol.CodeTaken, err.Error()
		switch {
		case errors.Is(err, names.ErrInvalid), errors.Is(err, names.ErrReserved):
			code = protocol.CodeInvalid
		case errors.Is(err, ErrLimit):
			code = protocol.CodeLimit
		}
		log.Info("claim refused", "subdomain", hello.Subdomain, "err", err)
		c.reject(code, msg)
		return
	}
	if replaced != nil {
		replaced.Close(protocol.CodeReplaced, "another client with your token took this address")
	}
	url := s.tunnelURL(t.Subdomain)
	if err := c.pc.Send(protocol.Msg{Type: protocol.TypeWelcome, URL: url, Session: t.ID, Subdomain: t.Subdomain}); err != nil {
		s.reg.Release(t)
		_ = sess.Close()
		return
	}
	log.Info("tunnel online", "url", url)

	s.controlLoop(c)

	s.reg.Release(t)
	t.rt.CloseIdleConnections()
	log.Info("tunnel offline", "url", url)
}

// claim picks the subdomain (random if none was asked for) and registers t.
func (s *Server) claim(t *Tunnel, hello protocol.Msg) (*Tunnel, error) {
	want := names.Normalize(hello.Subdomain)
	if want != "" {
		if err := names.Validate(want); err != nil {
			return nil, err
		}
		t.Subdomain = want
		return s.reg.Claim(t, hello.Resume)
	}
	var err error
	for range 5 {
		t.Subdomain = names.Random(rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
		var replaced *Tunnel
		if replaced, err = s.reg.Claim(t, ""); err == nil {
			return replaced, nil
		}
		if !errors.Is(err, ErrTaken) {
			return nil, err
		}
	}
	return nil, err
}

func (s *Server) validToken(tok string) bool {
	ok := 0
	for _, want := range s.cfg.Tokens {
		ok |= subtle.ConstantTimeCompare([]byte(tok), []byte(want))
	}
	return ok == 1 && tok != ""
}

// controlLoop answers and sends pings until the session ends or the client
// misses three pongs in a row.
func (s *Server) controlLoop(c *control) {
	pongs := make(chan struct{}, 1)
	go func() {
		for {
			m, err := c.pc.Recv()
			if err != nil {
				_ = c.sess.Close()
				return
			}
			switch m.Type {
			case protocol.TypePing:
				_ = c.pc.Send(protocol.Msg{Type: protocol.TypePong})
			case protocol.TypePong:
				select {
				case pongs <- struct{}{}:
				default:
				}
			}
		}
	}()
	tick := time.NewTicker(s.cfg.PingInterval)
	defer tick.Stop()
	missed := 0
	for {
		select {
		case <-c.sess.CloseChan():
			return
		case <-pongs:
			missed = 0
		case <-tick.C:
			if missed >= 3 {
				s.log.Info("client stopped answering pings")
				_ = c.sess.Close()
				return
			}
			missed++
			_ = c.pc.Send(protocol.Msg{Type: protocol.TypePing})
		}
	}
}
