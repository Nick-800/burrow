package client

import (
	"strings"
	"testing"
)

func TestUpgradeError(t *testing.T) {
	html := "<html>\n<head><title>502 Bad Gateway</title></head>\n<body>\n<center><h1>502 Bad Gateway</h1></center>\n</body>\n</html>"
	cases := []struct {
		status    int
		ctype     string
		body      string
		want      []string
		notWanted []string
	}{
		{502, "text/html", html, []string{"502 Bad Gateway", "proxy", "burrow server running"}, []string{"<", "\n"}},
		{400, "text/plain; charset=utf-8", "expected Upgrade: burrow/1\n", []string{"400 Bad Request", "Upgrade", "expected Upgrade: burrow/1"}, []string{"\n"}},
		{404, "text/plain", "404 page not found", []string{"404 Not Found", "/_burrow/connect", "burrow server?"}, nil},
		{500, "text/plain", strings.Repeat("x", 500), []string{"500 Internal Server Error", "…"}, nil},
	}
	for _, c := range cases {
		got := upgradeError(c.status, c.ctype, []byte(c.body)).Error()
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%d: %q lacks %q", c.status, got, w)
			}
		}
		for _, w := range c.notWanted {
			if strings.Contains(got, w) {
				t.Errorf("%d: %q contains %q", c.status, got, w)
			}
		}
		if len(got) > 300 {
			t.Errorf("%d: message too long (%d)", c.status, len(got))
		}
	}
}
