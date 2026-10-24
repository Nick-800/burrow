// Package config loads and saves burrow's client and server settings.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Client is ~/.config/burrow/config.toml.
type Client struct {
	Server string `toml:"server"`
	Token  string `toml:"token"`
}

// DefaultClientPath is <user config dir>/burrow/config.toml.
func DefaultClientPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "burrow", "config.toml"), nil
}

// LoadClient reads path; a missing file is not an error.
func LoadClient(path string) (Client, error) {
	var c Client
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := toml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// SaveClient writes c to path with mode 0600 (the token is a secret),
// creating the directory with 0700. The write is atomic.
func SaveClient(path string, c Client) error {
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, b)
}

// WriteFileAtomic writes b to path (0600, parent dir 0700) via a temp file
// and rename.
func WriteFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".burrow-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// FirstNonEmpty returns the first non-empty value: callers pass flag, env,
// then file values, in that order of precedence.
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Duration is a time.Duration written as "60s" in TOML.
type Duration struct{ time.Duration }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// Server is the server's config file. Flags override anything set here.
type Server struct {
	Domain              string   `toml:"domain"`
	Listen              string   `toml:"listen"`
	PublicURL           string   `toml:"public_url"`
	TLS                 string   `toml:"tls"`
	Tokens              []string `toml:"tokens"`
	Grace               Duration `toml:"grace"`
	MaxTunnelsPerToken  int      `toml:"max_tunnels_per_token"`
	MaxStreamsPerTunnel int      `toml:"max_streams_per_tunnel"`
	HTTPListen          string   `toml:"http_listen"`
	CertDir             string   `toml:"cert_dir"`
	ACMEEmail           string   `toml:"acme_email"`
	ACMECA              string   `toml:"acme_ca"`
	TrustedProxies      []string `toml:"trusted_proxies"`
	LogFormat           string   `toml:"log_format"`
}

// LoadServer reads a server config. Unknown keys are errors so typos don't
// silently fall back to defaults.
func LoadServer(path string) (Server, error) {
	var s Server
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	dec := toml.NewDecoder(bytes.NewReader(b)).DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return s, fmt.Errorf("%s: %s", path, sm.String())
		}
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}
