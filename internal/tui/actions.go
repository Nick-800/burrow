package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
)

const flashFor = 3 * time.Second

// actionDoneMsg carries the (already styled) result of an action.
type actionDoneMsg struct{ text string }

type clearFlashMsg struct{ seq int }

// setFlash shows text in the help line for a few seconds.
func (m Model) setFlash(text string) (Model, tea.Cmd) {
	m.flashSeq++
	m.flash = text
	seq := m.flashSeq
	return m, tea.Tick(flashFor, func(time.Time) tea.Msg { return clearFlashMsg{seq: seq} })
}

func failed(err error) actionDoneMsg {
	return actionDoneMsg{text: styleBad.Render("✕ " + err.Error())}
}

// replay runs the Replay action off the UI goroutine.
func (m Model) replay(id int) (tea.Model, tea.Cmd) {
	if id == 0 || m.actions.Replay == nil {
		return m, nil
	}
	do := m.actions.Replay
	return m, func() tea.Msg {
		newID, err := do(id)
		if err != nil {
			return failed(err)
		}
		return actionDoneMsg{text: styleOnline.Render(fmt.Sprintf("↻ replayed #%d → #%d", id, newID))}
	}
}
