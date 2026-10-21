package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/config"
	"github.com/Nick-800/burrow/internal/inspect"
	"github.com/Nick-800/burrow/internal/tui"
)

type httpFlags struct {
	subdomain  string
	host       string
	hostHeader string
	server     string
	connectTo  string
	token      string
	noTUI      bool
	json       bool
	newName    bool
}

func newHTTPCmd() *cobra.Command {
	var f httpFlags
	cmd := &cobra.Command{
		Use:   "http PORT",
		Short: "Expose a local HTTP port through your burrow server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHTTP(cmd.Context(), cmd.ErrOrStderr(), args[0], f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.subdomain, "subdomain", "", "subdomain to ask for (default: a random name)")
	fl.StringVar(&f.host, "host", "127.0.0.1", "local host the app listens on")
	fl.StringVar(&f.hostHeader, "host-header", "preserve", "Host header sent to the app: preserve (public host) or rewrite (local address)")
	fl.StringVar(&f.server, "server", "", "server base URL, e.g. https://burrow.example.com (env BURROW_SERVER)")
	fl.StringVar(&f.connectTo, "connect-to", "", "dial this host:port instead of the server URL's host")
	fl.StringVar(&f.token, "token", "", "client token (env BURROW_TOKEN)")
	fl.BoolVar(&f.noTUI, "no-tui", false, "print one line per request instead of the inspector")
	fl.BoolVar(&f.newName, "new-name", false, "don't reuse the random name this port had last time")
	fl.BoolVar(&f.json, "json", false, "print one JSON object per request (implies --no-tui)")
	return cmd
}

// localTarget turns a port and host into the "host:port" the proxy dials.
func localTarget(port, host string) (string, error) {
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return "", fmt.Errorf("bad port %q", port)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port), nil
}

func runHTTP(ctx context.Context, stderr io.Writer, port string, f httpFlags) error {
	target, err := localTarget(port, f.host)
	if err != nil {
		return err
	}
	var file config.Client
	if path, err := config.DefaultClientPath(); err == nil {
		if file, err = config.LoadClient(path); err != nil {
			return err
		}
	}
	cc := resolveClient(f.server, f.token, os.Getenv, file)
	f.server, f.token = cc.Server, cc.Token
	if f.server == "" || f.token == "" {
		return errors.New("no server or token: run `burrow login --server URL --token TOKEN` (or pass --server/--token, or set BURROW_SERVER/BURROW_TOKEN)")
	}
	if f.hostHeader != "preserve" && f.hostHeader != "rewrite" {
		return fmt.Errorf("--host-header must be preserve or rewrite, not %q", f.hostHeader)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	store := inspect.NewStore(inspect.DefaultCapacity)
	capture := inspect.Capture(store, inspect.DefaultBodyCap)
	opts := client.Options{
		Server: f.server, ConnectTo: f.connectTo, Token: f.token, Subdomain: f.subdomain,
		Target: target, HostHeader: f.hostHeader,
	}
	// Without --subdomain, ask for the random name this port had last time.
	var sticky *client.StickyNames
	portNum, _ := strconv.Atoi(port)
	if f.subdomain == "" {
		sticky, _ = client.LoadSticky(client.DefaultStickyPath())
		if !f.newName {
			opts.Subdomain, opts.PreferSubdomain = sticky.Get(portNum), true
		}
	}
	var c *client.Client
	remember := func(e client.Event) {
		if sticky != nil && e.Kind == client.Online && e.RTT == 0 && c != nil {
			if sub := c.Subdomain(); sub != "" && sub != sticky.Get(portNum) {
				_ = sticky.Set(portNum, sub)
			}
		}
	}

	opts.Handler = capture
	if f.noTUI || f.json || !isTerminal(os.Stdout) {
		opts.OnEvent = func(e client.Event) {
			remember(e)
			switch {
			case e.Kind == client.Online && e.RTT == 0:
				_, _ = fmt.Fprintf(stderr, "burrow: %s → http://%s\n", e.URL, target)
			case e.Kind == client.Reconnecting:
				_, _ = fmt.Fprintf(stderr, "burrow: connection lost (%v), reconnecting (attempt %d)\n", e.Err, e.Attempt)
			}
		}
		go inspect.NewPrinter(os.Stdout, f.json).Run(ctx, store)
		c = client.New(opts)
		return c.Run(ctx)
	}

	events := make(chan client.Event, 64)
	send := func(e client.Event) {
		select {
		case events <- e:
		default:
		}
	}
	opts.OnEvent = func(e client.Event) { remember(e); send(e) }
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c = client.New(opts)
	replayer := &inspect.Replayer{Handler: c.Handler()}
	actions := tui.Actions{
		Replay: func(id int) (int, error) {
			ex, ok := store.Get(id)
			if !ok {
				return 0, fmt.Errorf("request #%d is no longer in the inspector", id)
			}
			return replayer.Replay(ctx, ex)
		},
		Resend: func(raw []byte, replayOf int) (int, error) {
			req, err := inspect.ParseRaw(raw)
			if err != nil {
				return 0, err
			}
			return replayer.Send(ctx, req, replayOf)
		},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Run(ctx) // fatal errors arrive as Offline/Replaced events
	}()
	err = tui.Run(ctx, store, tui.Info{Target: target}, events, actions)
	cancel()
	<-done
	return err
}

// resolveClient applies precedence: flag, then environment, then config file.
func resolveClient(flagServer, flagToken string, getenv func(string) string, file config.Client) config.Client {
	return config.Client{
		Server: config.FirstNonEmpty(flagServer, getenv("BURROW_SERVER"), file.Server),
		Token:  config.FirstNonEmpty(flagToken, getenv("BURROW_TOKEN"), file.Token),
	}
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
