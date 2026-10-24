package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Nick-800/burrow/internal/config"
)

func TestLocalTarget(t *testing.T) {
	cases := []struct {
		port, host, want string
		ok               bool
	}{
		{"8000", "", "127.0.0.1:8000", true},
		{"8000", "192.168.1.5", "192.168.1.5:8000", true},
		{"8000", "::1", "[::1]:8000", true},
		{"0", "", "", false},
		{"70000", "", "", false},
		{"http", "", "", false},
	}
	for _, c := range cases {
		got, err := localTarget(c.port, c.host)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("localTarget(%q, %q) = %q, %v; want %q ok=%v", c.port, c.host, got, err, c.want, c.ok)
		}
	}
}

func TestDefaultPublicURL(t *testing.T) {
	cases := []struct{ domain, listen, tls, want string }{
		{"burrow.localhost", ":8080", "off", "http://burrow.localhost:8080"},
		{"burrow.localhost", "127.0.0.1:80", "off", "http://burrow.localhost"},
		{"burrow.example.com", ":443", "auto", "https://burrow.example.com"},
	}
	for _, c := range cases {
		if got := defaultPublicURL(c.domain, c.listen, c.tls); got != c.want {
			t.Errorf("defaultPublicURL(%q, %q, %q) = %q, want %q", c.domain, c.listen, c.tls, got, c.want)
		}
	}
}

func TestHTTPRequiresServerAndToken(t *testing.T) {
	t.Setenv("BURROW_SERVER", "")
	t.Setenv("BURROW_TOKEN", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // ignore the developer's real config
	root := NewRootCmd()
	root.SetArgs([]string{"http", "8000", "--no-tui"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected an error without --server/--token")
	}
}

func TestTokenNewFormat(t *testing.T) {
	var out bytes.Buffer
	root := NewRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"token", "new"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	tok := lines[0]
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(tok) {
		t.Fatalf("token %q is not 43 base64url chars", tok)
	}
	if !strings.Contains(out.String(), `tokens = ["`+tok+`"]`) {
		t.Fatalf("missing config hint:\n%s", out.String())
	}
}

func TestResolveClientPrecedence(t *testing.T) {
	file := config.Client{Server: "https://file", Token: "file-tok"}
	env := map[string]string{"BURROW_SERVER": "https://env"}
	getenv := func(k string) string { return env[k] }
	got := resolveClient("", "", getenv, file)
	if got.Server != "https://env" || got.Token != "file-tok" {
		t.Fatalf("env should beat file: %+v", got)
	}
	got = resolveClient("https://flag", "flag-tok", getenv, file)
	if got.Server != "https://flag" || got.Token != "flag-tok" {
		t.Fatalf("flags should win: %+v", got)
	}
}

func TestServerFlagsOverrideFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.toml")
	_ = os.WriteFile(path, []byte("domain = \"file.example\"\ntokens = [\"a\"]\nlisten = \":9000\"\n"), 0o600)
	cmd := newServerCmd()
	_ = cmd.Flags().Parse([]string{"--config", path, "--listen", ":7000"})
	f, err := serverSettings(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if f.domain != "file.example" || f.listen != ":7000" || len(f.tokens) != 1 {
		t.Fatalf("got %+v", f)
	}
}

func TestDefaultListen(t *testing.T) {
	if got := defaultListen("auto"); got != ":443" {
		t.Fatalf("auto: %q", got)
	}
	if got := defaultListen("off"); got != ":8080" {
		t.Fatalf("off: %q", got)
	}
}

func TestParseTrustedProxies(t *testing.T) {
	got, err := parseTrustedProxies([]string{"127.0.0.1/32", "10.0.0.0/8", "::1", " 192.168.1.5 "})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1/32", "10.0.0.0/8", "::1/128", "192.168.1.5/32"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if _, err := parseTrustedProxies([]string{"nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("bad entry: %v", err)
	}
}

func TestServerFileLimitsAndProxies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.toml")
	_ = os.WriteFile(path, []byte(`domain = "x.example"
tokens = ["a"]
max_tunnels_per_token = 9
max_streams_per_tunnel = 42
http_listen = ":8081"
trusted_proxies = ["127.0.0.1/32"]
`), 0o600)
	cmd := newServerCmd()
	_ = cmd.Flags().Parse([]string{"--config", path})
	f, err := serverSettings(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if f.maxTunnels != 9 || f.maxStreams != 42 || f.httpAddr != ":8081" || len(f.trusted) != 1 {
		t.Fatalf("file values not applied: %+v", f)
	}
}
