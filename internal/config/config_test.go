package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveClientPerms0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "burrow", "config.toml")
	if err := SaveClient(path, Client{Server: "https://b.example.com", Token: "t"}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %o, want 600", st.Mode().Perm())
	}
	if dst, _ := os.Stat(filepath.Dir(path)); dst.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %o, want 700", dst.Mode().Perm())
	}
}

func TestClientRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	want := Client{Server: "https://b.example.com", Token: "tok"}
	if err := SaveClient(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadClient(path)
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestLoadMissingIsZero(t *testing.T) {
	got, err := LoadClient(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil || got != (Client{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := FirstNonEmpty("", "env", "file"); got != "env" {
		t.Fatalf("got %q", got)
	}
	if got := FirstNonEmpty("", ""); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.toml")
	body := `domain = "burrow.example.com"
listen = ":443"
tls = "auto"
tokens = ["a", "b"]
grace = "90s"
max_tunnels_per_token = 3
trusted_proxies = ["127.0.0.1/32"]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadServer(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Domain != "burrow.example.com" || s.TLS != "auto" || len(s.Tokens) != 2 ||
		s.Grace.Duration != 90*time.Second || s.MaxTunnelsPerToken != 3 || s.TrustedProxies[0] != "127.0.0.1/32" {
		t.Fatalf("got %+v", s)
	}
}

func TestLoadServerRejectsUnknownKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.toml")
	_ = os.WriteFile(path, []byte("domian = \"typo\"\n"), 0o600)
	if _, err := LoadServer(path); err == nil || !strings.Contains(err.Error(), "domian") {
		t.Fatalf("err = %v, want unknown key error naming it", err)
	}
}
