package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nick-800/burrow/internal/inspect"
)

// run executes cmd and feeds its message back into m (one level deep).
func run(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c != nil {
				if _, isTick := c().(clearFlashMsg); !isTick {
					m = step(m, c())
				}
			}
		}
		return m
	}
	return step(m, msg)
}

func pressCmd(m Model, k string) (Model, tea.Cmd) {
	next, cmd := m.Update(key(k))
	return next.(Model), cmd
}

func TestReplayKeyCallsAction(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "POST", "/hook", 200, 0, true)
	m := newModel(s)
	var got int
	m.actions.Replay = func(id int) (int, error) { got = id; return 42, nil }
	m, cmd := pressCmd(m, "r")
	if cmd == nil {
		t.Fatal("r should return a command")
	}
	m = run(m, cmd)
	if got != 1 {
		t.Fatalf("Replay called with %d, want 1", got)
	}
	if v := plain(m); !strings.Contains(v, "replayed #1 → #42") {
		t.Fatalf("flash missing:\n%s", v)
	}
}

func TestReplayErrorIsShown(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "POST", "/hook", 200, 0, true)
	m := newModel(s)
	m.actions.Replay = func(int) (int, error) { return 0, inspect.ErrTruncatedBody }
	m, cmd := pressCmd(m, "r")
	if v := plain(run(m, cmd)); !strings.Contains(v, "truncated") {
		t.Fatalf("error not shown:\n%s", v)
	}
}

func TestReplayFromDetail(t *testing.T) {
	s := inspect.NewStore(10)
	addEx(s, "GET", "/a", 200, 0, true)
	m := press(newModel(s), "enter")
	called := false
	m.actions.Replay = func(int) (int, error) { called = true; return 2, nil }
	_, cmd := pressCmd(m, "r")
	run(m, cmd)
	if !called {
		t.Fatal("r in detail view should replay the open exchange")
	}
}

func TestFlashClears(t *testing.T) {
	m := newModel(inspect.NewStore(10))
	m, _ = m.setFlash("hello")
	if !strings.Contains(plain(m), "hello") {
		t.Fatal("flash not shown")
	}
	m = step(m, clearFlashMsg{seq: m.flashSeq})
	if strings.Contains(plain(m), "hello") {
		t.Fatal("flash should clear")
	}
}
