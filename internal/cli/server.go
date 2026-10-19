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

	"github.com/Nick-800/burrow/internal/config"
	"github.com/Nick-800/burrow/internal/server"
)

type serverFlags struct {
	listen    string
	domain    string
	tls       string
	tokens    []string
	publicURL string
	logFormat string
	grace     time.Duration
}

func newServerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the public burrow server (on your VPS)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := serverSettings(cmd)
			if err != nil {
				return err
			}
			return runServer(cmd.Context(), f)
		},
	}
	fl := cmd.Flags()
	fl.String("config", "", "server config file (TOML); flags override it")
	fl.String("listen", ":8080", "address to listen on")
	fl.String("domain", "", "apex domain; tunnels live at <name>.<domain>")
	fl.String("tls", "off", "TLS mode: off")
	fl.StringArray("token", nil, "accepted client token (repeatable)")
	fl.String("public-url", "", "base URL tunnels are announced under (default derived from --domain, --listen, --tls)")
	fl.String("log-format", "text", "log format: text or json")
	return cmd
}

// serverSettings merges the config file (if any) with flags; a flag the
// user set always wins.
func serverSettings(cmd *cobra.Command) (serverFlags, error) {
	fl := cmd.Flags()
	str := func(name string) string { v, _ := fl.GetString(name); return v }
	f := serverFlags{listen: str("listen"), domain: str("domain"), tls: str("tls"), publicURL: str("public-url"), logFormat: str("log-format")}
	f.tokens, _ = fl.GetStringArray("token")
	path := str("config")
	if path == "" {
		return f, nil
	}
	fc, err := config.LoadServer(path)
	if err != nil {
		return f, err
	}
	pick := func(flag string, dst *string, fileVal string) {
		if !fl.Changed(flag) && fileVal != "" {
			*dst = fileVal
		}
	}
	pick("listen", &f.listen, fc.Listen)
	pick("domain", &f.domain, fc.Domain)
	pick("tls", &f.tls, fc.TLS)
	pick("public-url", &f.publicURL, fc.PublicURL)
	pick("log-format", &f.logFormat, fc.LogFormat)
	if !fl.Changed("token") && len(fc.Tokens) > 0 {
		f.tokens = fc.Tokens
	}
	f.grace = fc.Grace.Duration
	return f, nil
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
	s, err := server.New(server.Config{Domain: f.domain, PublicURL: f.publicURL, Tokens: f.tokens, Grace: f.grace, Logger: log})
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
