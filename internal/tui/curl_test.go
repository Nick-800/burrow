package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Nick-800/burrow/internal/inspect"
)

func TestCopyCurlUsesClipboard(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/x", 200, 0, true)
	m := newModel(s)
	var copied string
	m.copy = func(s string) error { copied = s; return nil }
	m = press(m, "c")
	if copied != "curl 'https://myapp.burrow.example.com/x'" {
		t.Fatalf("copied %q", copied)
	}
	if !strings.Contains(plain(m), "copied curl") {
		t.Fatalf("no flash:\n%s", plain(m))
	}
}

func TestCopyCurlFallbackPopup(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/x", 200, 0, true)
	m := newModel(s)
	m.copy = func(string) error { return errors.New("no clipboard utility") }
	m = press(m, "c")
	v := plain(m)
	if !strings.Contains(v, "curl 'https://myapp.burrow.example.com/x'") || !strings.Contains(v, "no clipboard") {
		t.Fatalf("popup should show the command and why:\n%s", v)
	}
	if v = plain(press(m, "esc")); !strings.Contains(v, "METHOD") {
		t.Fatalf("esc should close the popup:\n%s", v)
	}
}
