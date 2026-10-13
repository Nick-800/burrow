package tui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Nick-800/burrow/internal/inspect"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestDetailTabSwitch(t *testing.T) {
	s := inspect.NewStore(10)
	id := s.Begin(&inspect.Exchange{
		Method: "POST", URL: "/hook", Host: "myapp.burrow.example.com", Proto: "HTTP/1.1", Start: t0,
		ReqHeader: http.Header{"Content-Type": {"application/json"}}, ReqBody: []byte(`{"req":1}`), ReqBodySize: 9,
	})
	s.Finish(id, func(e *inspect.Exchange) {
		e.Status, e.Done, e.Duration = 200, true, 84*time.Millisecond
		e.RespHeader = http.Header{"Content-Type": {"application/json"}}
		e.RespBody, e.RespBodySize = []byte(`{"resp":2}`), 10
	})
	m := press(newModel(s), "enter")
	v := plain(m)
	if !contains(v, "POST /hook HTTP/1.1") || !contains(v, `"req": 1`) || contains(v, `"resp"`) {
		t.Fatalf("request tab:\n%s", v)
	}
	v = plain(press(m, "tab"))
	if !contains(v, "200") || !contains(v, "84ms") || !contains(v, `"resp": 2`) || contains(v, `"req"`) {
		t.Fatalf("response tab:\n%s", v)
	}
	if v = plain(press(m, "esc")); !contains(v, "METHOD") {
		t.Fatalf("esc should return to the list:\n%s", v)
	}
}

func TestDetailScrolls(t *testing.T) {
	s := inspect.NewStore(10)
	body := strings.Repeat("line\n", 100) + "LAST"
	id := s.Begin(&inspect.Exchange{Method: "GET", URL: "/", Start: t0, ReqHeader: http.Header{}})
	s.Finish(id, func(e *inspect.Exchange) {
		e.Status, e.Done = 200, true
		e.RespHeader = http.Header{"Content-Type": {"text/plain"}}
		e.RespBody, e.RespBodySize = []byte(body), int64(len(body))
	})
	m := press(newModel(s), "enter", "tab")
	if contains(plain(m), "LAST") {
		t.Fatal("LAST should be below the fold")
	}
	if m = press(m, "G"); !contains(plain(m), "LAST") {
		t.Fatalf("G should scroll to the end:\n%s", plain(m))
	}
}
