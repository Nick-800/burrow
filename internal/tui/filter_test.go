package tui

import (
	"testing"
	"time"

	"github.com/Nick-800/burrow/internal/inspect"
)

func TestFilter(t *testing.T) {
	post500 := inspect.Exchange{Method: "POST", URL: "/webhooks/stripe", Status: 500, Done: true}
	get404 := inspect.Exchange{Method: "GET", URL: "/missing", Status: 404, Done: true}
	getAPI := inspect.Exchange{Method: "GET", URL: "/api/users?page=2", Status: 200, Done: true}
	pending := inspect.Exchange{Method: "GET", URL: "/slow"}
	cases := []struct {
		q    string
		ex   inspect.Exchange
		want bool
	}{
		{"", get404, true},
		{"post 5xx", post500, true},
		{"post 5xx", get404, false},
		{"/webhooks", post500, true},
		{"WEBHOOKS", post500, true},
		{"404", get404, true},
		{"404", post500, false},
		{"4xx", get404, true},
		{"GET /api", getAPI, true},
		{"GET /api", get404, false},
		{"2xx", pending, false},
	}
	for _, c := range cases {
		if got := parseFilter(c.q).match(c.ex); got != c.want {
			t.Errorf("filter %q on %s %s %d = %v, want %v", c.q, c.ex.Method, c.ex.URL, c.ex.Status, got, c.want)
		}
	}
}

func TestFilterKeys(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/a", 200, 0, true)
	addEx(s, "POST", "/b", 201, time.Second, true)
	m := press(newModel(s), "/", "p", "o", "s", "t", "enter")
	if rows := m.visible(); len(rows) != 1 || rows[0].Method != "POST" {
		t.Fatalf("visible = %v", rows)
	}
	if v := plain(m); !contains(v, "filter: post") {
		t.Fatalf("active filter should be shown:\n%s", v)
	}
	m = press(m, "/", "esc")
	if rows := m.visible(); len(rows) != 2 {
		t.Fatalf("esc should clear the filter, visible = %d", len(rows))
	}
}
