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
	httpAddr  string
	certDir   string
	acmeEmail string
	acmeCA    string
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
	fl.String("listen", "", "address to listen on (default :443 with --tls auto, :8080 with --tls off)")
	fl.String("domain", "", "apex domain; tunnels live at <name>.<domain>")
	fl.String("tls", "off", "TLS mode: auto (Let's Encrypt, needs ports 80 and 443) or off (plain HTTP, e.g. behind nginx/Caddy)")
	fl.String("http-listen", ":80", "with --tls auto: address for ACME challenges and http→https redirects")
	fl.String("cert-dir", "/var/lib/burrow/certs", "with --tls auto: where certificates are stored")
	fl.String("acme-email", "", "with --tls auto: email for Let's Encrypt expiry notices")
	fl.String("acme-ca", "", "with --tls auto: ACME directory URL (default Let's Encrypt production)")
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
	f := serverFlags{
		listen: str("listen"), domain: str("domain"), tls: str("tls"), publicURL: str("public-url"), logFormat: str("log-format"),
		httpAddr: str("http-listen"), certDir: str("cert-dir"), acmeEmail: str("acme-email"), acmeCA: str("acme-ca"),
	}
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
	pick("cert-dir", &f.certDir, fc.CertDir)
	pick("acme-email", &f.acmeEmail, fc.ACMEEmail)
	pick("acme-ca", &f.acmeCA, fc.ACMECA)
	if !fl.Changed("token") && len(fc.Tokens) > 0 {
		f.tokens = fc.Tokens
	}
	f.grace = fc.Grace.Duration
	return f, nil
}

// defaultListen is :443 for automatic TLS and :8080 for plain HTTP.
func defaultListen(tlsMode string) string {
	if tlsMode == "auto" {
		return ":443"
	}
	return ":8080"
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
	if f.tls != "off" && f.tls != "auto" {
		return fmt.Errorf("unknown --tls mode %q (want auto or off)", f.tls)
	}
	if f.listen == "" {
		f.listen = defaultListen(f.tls)
	}
	if f.publicURL == "" {
		f.publicURL = defaultPublicURL(f.domain, f.listen, f.tls)
	}
	s, err := server.New(server.Config{Domain: f.domain, PublicURL: f.publicURL, Tokens: f.tokens, Grace: f.grace, Logger: log})
	if err != nil {
		return err
	}
	defer s.Shutdown()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if f.tls == "auto" {
		return s.ServeAutoTLS(ctx, server.AutoTLS{
			HTTPSAddr: f.listen, HTTPAddr: f.httpAddr, CertDir: f.certDir, Email: f.acmeEmail, CA: f.acmeCA,
		})
	}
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
