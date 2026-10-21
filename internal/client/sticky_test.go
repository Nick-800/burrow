package client

import (
	"path/filepath"
	"testing"
)

func TestStickyRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "names.toml")
	s, err := LoadSticky(path)
	if err != nil || s.Get(8000) != "" {
		t.Fatalf("fresh: %q, %v", s.Get(8000), err)
	}
	if err := s.Set(8000, "quiet-otter-42"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(3000, "bold-yak-11"); err != nil {
		t.Fatal(err)
	}
	again, err := LoadSticky(path)
	if err != nil || again.Get(8000) != "quiet-otter-42" || again.Get(3000) != "bold-yak-11" {
		t.Fatalf("reloaded: %q %q %v", again.Get(8000), again.Get(3000), err)
	}
}

func TestDefaultStickyPath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/x/state")
	if got := DefaultStickyPath(); got != "/x/state/burrow/names.toml" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/u")
	if got := DefaultStickyPath(); got != "/home/u/.local/state/burrow/names.toml" {
		t.Fatalf("got %q", got)
	}
}
