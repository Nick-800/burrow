package tui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Nick-800/burrow/internal/inspect"
)

func TestEditorPick(t *testing.T) {
	have := map[string]bool{"nano": true, "vi": true}
	look := func(name string) (string, error) {
		if have[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	cases := []struct {
		visual, editor string
		have           map[string]bool
		want           []string
	}{
		{"code -w", "vim", have, []string{"code", "-w"}},
		{"", "vim", have, []string{"vim"}},
		{"", "", have, []string{"/usr/bin/nano"}},
		{"", "", map[string]bool{"vi": true}, []string{"/usr/bin/vi"}},
	}
	for _, c := range cases {
		have = c.have
		env := map[string]string{"VISUAL": c.visual, "EDITOR": c.editor}
		got, err := pickEditor(func(k string) string { return env[k] }, look)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("VISUAL=%q EDITOR=%q: got %v, %v; want %v", c.visual, c.editor, got, err, c.want)
		}
	}
	have = map[string]bool{}
	if _, err := pickEditor(func(string) string { return "" }, look); err == nil {
		t.Error("no editor anywhere should be an error")
	}
}

func editModel(t *testing.T, content string, resend func([]byte, int) (int, error)) (Model, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "req.http")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newModel(inspect.NewStore(10))
	m.actions.Resend = resend
	m.edit = editState{path: path, of: 5}
	return m, path
}

func TestEditorDoneResendsAndCleansUp(t *testing.T) {
	var gotRaw string
	var gotOf int
	m, path := editModel(t, "GET / HTTP/1.1\nHost: h\n\n", func(raw []byte, of int) (int, error) {
		gotRaw, gotOf = string(raw), of
		return 6, nil
	})
	next, cmd := m.Update(editorDoneMsg{})
	m = run(next.(Model), cmd)
	if gotRaw != "GET / HTTP/1.1\nHost: h\n\n" || gotOf != 5 {
		t.Fatalf("Resend got %q of=%d", gotRaw, gotOf)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("temp file should be removed after a successful resend")
	}
	if m.edit.path != "" || !strings.Contains(plain(m), "sent #6") {
		t.Fatalf("edit state not cleared or no flash:\n%s", plain(m))
	}
}

func TestEditorParseErrorKeepsFile(t *testing.T) {
	m, path := editModel(t, "garbage\n", func([]byte, int) (int, error) {
		return 0, &inspect.ParseError{Line: 1, Msg: "expected METHOD PATH HTTP/1.1"}
	})
	next, cmd := m.Update(editorDoneMsg{})
	m = run(next.(Model), cmd)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("file must be kept after a parse error")
	}
	if m.edit.path != path || !strings.Contains(plain(m), "line 1") {
		t.Fatalf("want edit kept and error shown:\n%s", plain(m))
	}
}
