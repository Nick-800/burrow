package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Nick-800/burrow/internal/server"
)

type serverFlags struct {
	listen    string
	domain    string
	tls       string
	tokens    []string
	publicURL string
	logFormat string
}

func newServerCmd() *cobra.Command {
	var f serverFlags
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the public burrow server (on your VPS)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServer(cmd.Context(), f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.listen, "listen", ":8080", "address to listen on")
	fl.StringVar(&f.domain, "domain", "", "apex domain; tunnels live at <name>.<domain>")
	fl.StringVar(&f.tls, "tls", "off", "TLS mode: off")
	fl.StringArrayVar(&f.tokens, "token", nil, "accepted client token (repeatable)")
	fl.StringVar(&f.publicURL, "public-url", "", "base URL tunnels are announced under (default derived from --domain, --listen, --tls)")
	fl.StringVar(&f.logFormat, "log-format", "text", "log format: text or json")
	return cmd
}

// defaultPublicURL is https://<domain> with TLS, otherwise
// http://<domain>[:port] using the listen port.
func defaultPublicURL(domain, listen, tlsMode string) string {
	if tlsMode != "off" {
		return "https://" + domain
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "80" {
		return "http://" + domain
	}
	return "http://" + domain + ":" + port
}

func newLogger(format string) (*slog.Logger, error) {
	switch format {
	case "text":
		return slog.New(slog.NewTextHandler(os.Stderr, nil)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(os.Stderr, nil)), nil
	default:
		return nil, fmt.Errorf("unknown --log-format %q (want text or json)", format)
	}
}

func runServer(ctx context.Context, f serverFlags) error {
	log, err := newLogger(f.logFormat)
	if err != nil {
		return err
	}
	if f.domain == "" {
		return errors.New("--domain is required")
	}
	if len(f.tokens) == 0 {
		return errors.New("at least one --token is required (generate one with `burrow token new`)")
	}
	if f.tls != "off" {
		return fmt.Errorf("unknown --tls mode %q", f.tls)
	}
	if f.publicURL == "" {
		f.publicURL = defaultPublicURL(f.domain, f.listen, f.tls)
	}
	s, err := server.New(server.Config{Domain: f.domain, PublicURL: f.publicURL, Tokens: f.tokens, Logger: log})
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	hs := &http.Server{
		Addr:              f.listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("burrow server listening", "addr", f.listen, "public", f.publicURL)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return hs.Shutdown(sctx)
}
