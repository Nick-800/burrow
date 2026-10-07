package cli

import "testing"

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
	root := NewRootCmd()
	root.SetArgs([]string{"http", "8000", "--no-tui"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected an error without --server/--token")
	}
}
