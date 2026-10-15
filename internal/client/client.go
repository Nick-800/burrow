// Package client implements the laptop side of a burrow tunnel.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/Nick-800/burrow/internal/protocol"
)

// Options configures a Client.
type Options struct {
	Server     string // base URL, e.g. https://burrow.example.com
	ConnectTo  string // optional host:port to dial instead of Server's host
	Token      string
	Subdomain  string // empty asks the server for a random name
	Target     string // local "host:port"
	HostHeader string // "preserve" (default) or "rewrite"
	// Handler wraps the local proxy, e.g. with request capture.
	Handler func(next http.Handler) http.Handler
	OnEvent func(Event)
	Logger  *slog.Logger

	pingInterval time.Duration
	dialHook     func(net.Conn) net.Conn // tests: wrap the raw connection
}

// EventKind says what happened to the tunnel.
type EventKind int

const (
	Online EventKind = iota
	Reconnecting
	Offline
	Replaced
)

func (k EventKind) String() string {
	return [...]string{"online", "reconnecting", "offline", "replaced"}[k]
}

// Event reports a change in the tunnel's state.
type Event struct {
	Kind    EventKind
	URL     string
	Attempt int
	Err     error
	RTT     time.Duration
}

// RemoteError is an error the server sent on the control stream.
type RemoteError struct {
	Code    string
	Message string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("server refused (%s): %s", e.Code, e.Message)
}

// Client keeps a tunnel open and serves its requests.
type Client struct {
	opts    Options
	handler http.Handler

	mu      sync.Mutex
	url     string
	session string
}

// New returns a Client; call Run to connect.
func New(opts Options) *Client {
	if opts.HostHeader == "" {
		opts.HostHeader = "preserve"
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.pingInterval == 0 {
		opts.pingInterval = 15 * time.Second
	}
	h := newLocalProxy(opts.Target, opts.HostHeader, slog.NewLogLogger(opts.Logger.Handler(), slog.LevelDebug))
	if opts.Handler != nil {
		h = opts.Handler(h)
	}
	return &Client{opts: opts, handler: h}
}

// Handler is the chain tunnel requests go through (Options.Handler around
// the local proxy). Replays use it to reach the local app directly.
func (c *Client) Handler() http.Handler { return c.handler }

// URL is the public URL, once the server has assigned one.
func (c *Client) URL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.url
}

func (c *Client) emit(e Event) {
	if c.opts.OnEvent != nil {
		c.opts.OnEvent(e)
	}
}

// Run connects and serves until ctx is cancelled or the session ends.
// Cancellation returns nil.
func (c *Client) Run(ctx context.Context) error {
	err := c.runSession(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (c *Client) runSession(ctx context.Context) error {
	server, err := url.Parse(c.opts.Server)
	if err != nil || (server.Scheme != "http" && server.Scheme != "https") {
		return fmt.Errorf("bad server URL %q", c.opts.Server)
	}
	conn, err := dial(ctx, server, c.opts.ConnectTo)
	if err != nil {
		return err
	}
	if c.opts.dialHook != nil {
		conn = c.opts.dialHook(conn)
	}
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.MaxStreamWindowSize = 1 << 20
	cfg.LogOutput = io.Discard
	sess, err := yamux.Client(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = sess.Close() }()

	stream, err := sess.Open()
	if err != nil {
		return err
	}
	pc := protocol.NewConn(stream)
	c.mu.Lock()
	resume := c.session
	c.mu.Unlock()
	if err := pc.Send(protocol.Msg{
		Type: protocol.TypeHello, Version: protocol.Version, Token: c.opts.Token,
		Subdomain: c.opts.Subdomain, Resume: resume,
	}); err != nil {
		return err
	}
	_ = stream.SetReadDeadline(time.Now().Add(handshakeTimeout))
	reply, err := pc.Recv()
	_ = stream.SetReadDeadline(time.Time{})
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	if reply.Type == protocol.TypeError {
		return &RemoteError{Code: reply.Code, Message: reply.Message}
	}
	if reply.Type != protocol.TypeWelcome {
		return fmt.Errorf("handshake: unexpected %q message", reply.Type)
	}
	c.mu.Lock()
	c.url, c.session = reply.URL, reply.Session
	c.mu.Unlock()
	c.emit(Event{Kind: Online, URL: reply.URL})

	srv := &http.Server{Handler: c.handler, ErrorLog: slog.NewLogLogger(c.opts.Logger.Handler(), slog.LevelDebug)}
	go func() { _ = srv.Serve(sess) }()
	defer func() { _ = srv.Close() }()

	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	return c.controlLoop(sess, pc, reply.URL)
}

// controlLoop pings the server for RTT and handles its messages until the
// session ends. A server error message (e.g. replaced) is returned.
func (c *Client) controlLoop(sess *yamux.Session, pc *protocol.Conn, publicURL string) error {
	remote := make(chan error, 1)
	pongs := make(chan struct{}, 1)
	go func() {
		for {
			m, err := pc.Recv()
			if err != nil {
				remote <- nil
				_ = sess.Close()
				return
			}
			switch m.Type {
			case protocol.TypePing:
				_ = pc.Send(protocol.Msg{Type: protocol.TypePong})
			case protocol.TypePong:
				select {
				case pongs <- struct{}{}:
				default:
				}
			case protocol.TypeError:
				remote <- &RemoteError{Code: m.Code, Message: m.Message}
				_ = sess.Close()
				return
			}
		}
	}()
	tick := time.NewTicker(c.opts.pingInterval)
	defer tick.Stop()
	var sent time.Time
	for {
		select {
		case <-sess.CloseChan():
			select {
			case err := <-remote:
				if err != nil {
					return err
				}
			case <-time.After(100 * time.Millisecond):
			}
			return errors.New("connection to server lost")
		case <-pongs:
			if !sent.IsZero() {
				c.emit(Event{Kind: Online, URL: publicURL, RTT: time.Since(sent)})
			}
		case <-tick.C:
			sent = time.Now()
			_ = pc.Send(protocol.Msg{Type: protocol.TypePing})
		}
	}
}
