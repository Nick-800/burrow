package tui

import (
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/inspect"
)

var update = flag.Bool("update", false, "rewrite golden files")

var t0 = time.Date(2026, 9, 13, 14, 1, 40, 0, time.UTC)

func addEx(s *inspect.Store, method, path string, status int, offset time.Duration, done bool) int {
	return s.Begin(&inspect.Exchange{
		Method: method, URL: path, Start: t0.Add(offset), Status: status, Done: done,
		Duration: 12 * time.Millisecond, RespBodySize: 1234,
	})
}

func newModel(s *inspect.Store) Model {
	m := New(s, Info{PublicURL: "https://myapp.burrow.example.com", Target: "localhost:8000"})
	return step(m, tea.WindowSizeMsg{Width: 100, Height: 20}, StoreEventMsg{})
}

func step(m Model, msgs ...tea.Msg) Model {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		m = step(m, key(k))
	}
	return m
}

func plain(m Model) string { return ansi.Strip(m.View().Content) }

func TestListShowsNewestFirst(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/one", 200, 0, true)
	addEx(s, "GET", "/two", 200, time.Second, true)
	addEx(s, "GET", "/three", 200, 2*time.Second, true)
	v := plain(newModel(s))
	i1, i2, i3 := strings.Index(v, "/one"), strings.Index(v, "/two"), strings.Index(v, "/three")
	if i1 < 0 || i2 < 0 || i3 < 0 || i3 > i2 || i2 > i1 {
		t.Fatalf("want newest first:\n%s", v)
	}
}

func TestCursorMovesAndClamps(t *testing.T) {
	s := inspect.NewStore(10)
	for i := range 3 {
		addEx(s, "GET", "/p", 200, time.Duration(i)*time.Second, true)
	}
	m := newModel(s)
	if m = press(m, "k", "up"); m.SelectedID() != 3 {
		t.Fatalf("at top, selected = %d, want 3", m.SelectedID())
	}
	if m = press(m, "j", "down", "j", "j"); m.SelectedID() != 1 {
		t.Fatalf("after moving past the end, selected = %d, want 1", m.SelectedID())
	}
	if m = press(m, "g"); m.SelectedID() != 3 {
		t.Fatalf("g: selected = %d, want 3", m.SelectedID())
	}
	if m = press(m, "G"); m.SelectedID() != 1 {
		t.Fatalf("G: selected = %d, want 1", m.SelectedID())
	}
}

func TestSelectionFollowsNewestOnlyAtTop(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/a", 200, 0, true)
	addEx(s, "GET", "/b", 200, time.Second, true)
	m := newModel(s)
	addEx(s, "GET", "/c", 200, 2*time.Second, true)
	if m = step(m, StoreEventMsg{}); m.SelectedID() != 3 {
		t.Fatalf("at top should follow newest, selected = %d", m.SelectedID())
	}
	m = press(m, "j") // now on 2
	addEx(s, "GET", "/d", 200, 3*time.Second, true)
	if m = step(m, StoreEventMsg{}); m.SelectedID() != 2 {
		t.Fatalf("selection should stay on item 2, got %d", m.SelectedID())
	}
}

func TestPauseFreezesOrder(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/before", 200, 0, true)
	m := press(newModel(s), "p")
	addEx(s, "GET", "/during", 200, time.Second, true)
	m = step(m, StoreEventMsg{})
	if v := plain(m); strings.Contains(v, "/during") || !strings.Contains(v, "paused") {
		t.Fatalf("paused view should hide new rows and say paused:\n%s", v)
	}
	if v := plain(press(m, "p")); !strings.Contains(v, "/during") {
		t.Fatalf("unpausing should show new rows:\n%s", v)
	}
}

func TestStatusBarStates(t *testing.T) {
	m := newModel(inspect.NewStore(10))
	cases := []struct {
		ev   client.Event
		want []string
	}{
		{client.Event{Kind: client.Online, RTT: 18 * time.Millisecond}, []string{"● online", "18ms"}},
		{client.Event{Kind: client.Reconnecting, Attempt: 3}, []string{"◌ reconnecting (3)"}},
		{client.Event{Kind: client.Offline}, []string{"✕ offline"}},
		{client.Event{Kind: client.Replaced}, []string{"✕ replaced"}},
	}
	for _, c := range cases {
		v := plain(step(m, ClientEventMsg(c.ev)))
		header := strings.SplitN(v, "\n", 2)[0]
		for _, w := range c.want {
			if !strings.Contains(header, w) {
				t.Errorf("event %v: header %q missing %q", c.ev.Kind, header, w)
			}
		}
	}
}

func TestQuitKeys(t *testing.T) {
	m := newModel(inspect.NewStore(10))
	for _, k := range []string{"q", "ctrl+c"} {
		_, cmd := m.Update(key(k))
		if cmd == nil {
			t.Fatalf("%s: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%s: want tea.Quit", k)
		}
	}
}

func TestViewUsesAltScreen(t *testing.T) {
	if !newModel(inspect.NewStore(10)).View().AltScreen {
		t.Fatal("inspector should run in the alternate screen")
	}
}

func TestListGolden(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/", 200, 0, true)
	replayOf := addEx(s, "POST", "/webhooks/stripe", 500, 18*time.Second, true)
	addEx(s, "GET", "/api/users?page=2", 200, 29*time.Second, true)
	id := s.Begin(&inspect.Exchange{Method: "POST", URL: "/webhooks/stripe", Start: t0.Add(31 * time.Second), ReplayOf: replayOf})
	s.Finish(id, func(e *inspect.Exchange) {
		e.Status, e.Done, e.Duration, e.RespBodySize = 200, true, 40*time.Millisecond, 100
	})
	addEx(s, "GET", "/slow", 0, 33*time.Second, false)
	m := step(newModel(s), ClientEventMsg(client.Event{Kind: client.Online, RTT: 18 * time.Millisecond}))
	got := plain(m)
	path := "testdata/list.golden"
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create)", err)
	}
	if got != string(want) {
		t.Fatalf("view differs from %s:\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

func TestConnectingUntilFirstEvent(t *testing.T) {
	m := New(inspect.NewStore(10), Info{Target: "localhost:8000"})
	m = step(m, tea.WindowSizeMsg{Width: 100, Height: 20})
	if h := strings.SplitN(plain(m), "\n", 2)[0]; !strings.Contains(h, "◌ connecting") {
		t.Fatalf("header = %q, want connecting", h)
	}
	m = step(m, ClientEventMsg(client.Event{Kind: client.Online, URL: "https://quiet-otter-42.burrow.example.com"}))
	if h := strings.SplitN(plain(m), "\n", 2)[0]; !strings.Contains(h, "quiet-otter-42") || !strings.Contains(h, "● online") {
		t.Fatalf("header = %q, want URL from Online event", h)
	}
}

func TestOfflineErrorIsShown(t *testing.T) {
	m := newModel(inspect.NewStore(10))
	m = step(m, ClientEventMsg(client.Event{Kind: client.Offline, Err: errors.New("server refused (bad_token): token not accepted")}))
	if v := plain(m); !strings.Contains(v, "bad_token") {
		t.Fatalf("offline error not shown:\n%s", v)
	}
}

func TestTickRefreshesMissedEvents(t *testing.T) {
	s := inspect.NewStore(10)
	m := newModel(s)
	addEx(s, "GET", "/missed", 200, 0, true) // no StoreEventMsg delivered
	if v := plain(step(m, tickMsg{})); !strings.Contains(v, "/missed") {
		t.Fatal("tick should pick up rows whose events were dropped")
	}
}

func TestOnlineClearsConnectionError(t *testing.T) {
	m := newModel(inspect.NewStore(10))
	m = step(m, ClientEventMsg(client.Event{Kind: client.Reconnecting, Attempt: 1, Err: errors.New("connection to server lost")}))
	if !strings.Contains(plain(m), "connection to server lost") {
		t.Fatal("reconnect reason should be shown")
	}
	m = step(m, ClientEventMsg(client.Event{Kind: client.Online, URL: "https://x"}))
	if strings.Contains(plain(m), "connection to server lost") {
		t.Fatal("coming back online should clear the error")
	}
}
