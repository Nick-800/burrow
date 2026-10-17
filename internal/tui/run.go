package tui

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/inspect"
)

// Actions are the side effects the inspector can trigger.
type Actions struct {
	Replay func(id int) (newID int, err error)
	// Resend parses an edited raw request and sends it, recorded as a
	// replay of replayOf. Parse failures are *inspect.ParseError.
	Resend func(raw []byte, replayOf int) (newID int, err error)
}

const refreshEvery = 500 * time.Millisecond

// tickMsg refreshes the list in case store events were dropped.
type tickMsg struct{}

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

// Run shows the inspector until the user quits or ctx ends.
func Run(ctx context.Context, store *inspect.Store, info Info, events <-chan client.Event, actions Actions) error {
	m := New(store, info)
	m.actions = actions
	p := tea.NewProgram(m, tea.WithContext(ctx))

	sub, cancel := store.Subscribe(256)
	defer cancel()
	go func() {
		for e := range sub {
			p.Send(StoreEventMsg(e))
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-events:
				p.Send(ClientEventMsg(e))
			}
		}
	}()
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}
