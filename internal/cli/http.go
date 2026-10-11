package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Nick-800/burrow/internal/client"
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
	if f.server == "" {
		f.server = os.Getenv("BURROW_SERVER")
	}
	if f.token == "" {
		f.token = os.Getenv("BURROW_TOKEN")
	}
	if f.server == "" || f.token == "" {
		return errors.New("--server and --token are required (or set BURROW_SERVER and BURROW_TOKEN)")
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

	if f.noTUI || !isTerminal(os.Stdout) {
		opts.Handler = func(next http.Handler) http.Handler { return accessLog(stderr)(capture(next)) }
		opts.OnEvent = func(e client.Event) {
			if e.Kind == client.Online && e.RTT == 0 {
				_, _ = fmt.Fprintf(stderr, "burrow: %s → http://%s\n", e.URL, target)
			}
		}
		return client.New(opts).Run(ctx)
	}

	events := make(chan client.Event, 64)
	send := func(e client.Event) {
		select {
		case events <- e:
		default:
		}
	}
	opts.Handler = capture
	opts.OnEvent = send
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := client.New(opts).Run(ctx); err != nil {
			send(client.Event{Kind: client.Offline, Err: err})
		}
	}()
	err = tui.Run(ctx, store, tui.Info{Target: target}, events, tui.Actions{})
	cancel()
	<-done
	return err
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// accessLog prints "15:04:05 GET /path 200 12ms" per request.
func accessLog(w io.Writer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sr := &statusRecorder{ResponseWriter: rw, status: http.StatusOK}
			next.ServeHTTP(sr, r)
			_, _ = fmt.Fprintf(w, "%s %s %s %d %s\n", start.Format("15:04:05"), r.Method, r.URL.RequestURI(),
				sr.status, time.Since(start).Round(time.Millisecond))
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and Hijack.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
