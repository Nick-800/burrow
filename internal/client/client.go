// Package client implements the laptop side of a burrow tunnel.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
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
	Server    string // base URL, e.g. https://burrow.example.com
	ConnectTo string // optional host:port to dial instead of Server's host
	Token     string
	Subdomain string // empty asks the server for a random name
	// PreferSubdomain treats Subdomain as a wish: if another token holds it
	// (or it's invalid), take a random name instead of failing.
	PreferSubdomain bool
	Target          string // local "host:port"
	HostHeader      string // "preserve" (default) or "rewrite"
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
	sub     string // subdomain the server assigned; reused on reconnect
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

// Subdomain is the name the server assigned, once online.
func (c *Client) Subdomain() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sub
}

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

// Run keeps the tunnel up until ctx is cancelled, reconnecting with backoff
// after network failures. Errors the server sends (bad token, replaced, …)
// end it; cancellation returns nil.
func (c *Client) Run(ctx context.Context) error {
	if u, err := url.Parse(c.opts.Server); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		err := fmt.Errorf("bad server URL %q (want http:// or https://)", c.opts.Server)
		c.emit(Event{Kind: Offline, Err: err})
		return err
	}
	bo := newBackoff(500*time.Millisecond, 30*time.Second, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	attempt := 0
	for {
		err := c.runSession(ctx, func() { bo.Reset(); attempt = 0 })
		if ctx.Err() != nil {
			return nil
		}
		var re *RemoteError
		if errors.As(err, &re) && !retryable(re.Code) {
			kind := Offline
			if re.Code == protocol.CodeReplaced {
				kind = Replaced
			}
			c.emit(Event{Kind: kind, Err: err})
			return err
		}
		attempt++
		c.emit(Event{Kind: Reconnecting, Attempt: attempt, Err: err})
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(bo.Next()):
		}
	}
}

func retryable(code string) bool {
	return code == protocol.CodeShuttingDown || code == protocol.CodeRateLimited
}

// handshake dials the server, opens yamux and the control stream, and
// exchanges hello/welcome. On success the caller owns sess.
func handshake(ctx context.Context, opts Options, hello protocol.Msg) (*yamux.Session, *protocol.Conn, protocol.Msg, error) {
	server, err := url.Parse(opts.Server)
	if err != nil || (server.Scheme != "http" && server.Scheme != "https") {
		return nil, nil, protocol.Msg{}, fmt.Errorf("bad server URL %q", opts.Server)
	}
	conn, err := dial(ctx, server, opts.ConnectTo)
	if err != nil {
		return nil, nil, protocol.Msg{}, err
	}
	if opts.dialHook != nil {
		conn = opts.dialHook(conn)
	}
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.MaxStreamWindowSize = 1 << 20
	cfg.LogOutput = io.Discard
	sess, err := yamux.Client(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, nil, protocol.Msg{}, err
	}
	fail := func(err error) (*yamux.Session, *protocol.Conn, protocol.Msg, error) {
		_ = sess.Close()
		return nil, nil, protocol.Msg{}, err
	}
	stream, err := sess.Open()
	if err != nil {
		return fail(err)
	}
	pc := protocol.NewConn(stream)
	hello.Type, hello.Version, hello.Token = protocol.TypeHello, protocol.Version, opts.Token
	if err := pc.Send(hello); err != nil {
		return fail(err)
	}
	_ = stream.SetReadDeadline(time.Now().Add(handshakeTimeout))
	reply, err := pc.Recv()
	_ = stream.SetReadDeadline(time.Time{})
	switch {
	case err != nil:
		return fail(fmt.Errorf("handshake: %w", err))
	case reply.Type == protocol.TypeError:
		return fail(&RemoteError{Code: reply.Code, Message: reply.Message})
	case reply.Type != protocol.TypeWelcome:
		return fail(fmt.Errorf("handshake: unexpected %q message", reply.Type))
	}
	return sess, pc, reply, nil
}

// Probe checks that the server is reachable and accepts the token, without
// opening a tunnel.
func Probe(ctx context.Context, opts Options) error {
	sess, _, _, err := handshake(ctx, opts, protocol.Msg{Probe: true})
	if err != nil {
		return err
	}
	return sess.Close()
}

func (c *Client) runSession(ctx context.Context, onOnline func()) error {
	c.mu.Lock()
	resume, sub := c.session, c.sub
	c.mu.Unlock()
	if sub == "" {
		sub = c.opts.Subdomain
	}
	sess, pc, reply, err := handshake(ctx, c.opts, protocol.Msg{Subdomain: sub, Resume: resume})
	var re *RemoteError
	if err != nil && c.opts.PreferSubdomain && sub != "" && resume == "" && errors.As(err, &re) &&
		(re.Code == protocol.CodeTaken || re.Code == protocol.CodeInvalid) {
		c.opts.Logger.Info("preferred subdomain unavailable, using a random one", "subdomain", sub, "reason", re.Code)
		sess, pc, reply, err = handshake(ctx, c.opts, protocol.Msg{})
	}
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	c.mu.Lock()
	c.url, c.session, c.sub = reply.URL, reply.Session, reply.Subdomain
	c.mu.Unlock()
	onOnline()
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
	missed := 0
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
			missed = 0
			if !sent.IsZero() {
				c.emit(Event{Kind: Online, URL: publicURL, RTT: time.Since(sent)})
			}
		case <-tick.C:
			if missed >= 3 {
				_ = sess.Close()
				return errors.New("server stopped answering (connection went stale)")
			}
			missed++
			sent = time.Now()
			go func() { _ = pc.Send(protocol.Msg{Type: protocol.TypePing}) }() // a stale conn may block writes
		}
	}
}
