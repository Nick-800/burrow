// Package tui is burrow's terminal request inspector.
package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/inspect"
)

// Info is what the header shows about the tunnel.
type Info struct {
	PublicURL string
	Target    string
}

// StoreEventMsg tells the model the store changed.
type StoreEventMsg inspect.Event

// ClientEventMsg carries a tunnel state change.
type ClientEventMsg client.Event

// Model is the inspector's Bubble Tea model.
type Model struct {
	store *inspect.Store
	info  Info

	width, height int
	rows          []inspect.Exchange // newest first
	cursor        int
	paused        bool
	pendingNew    int

	conn      client.Event
	connected bool          // any client event seen yet
	rtt       time.Duration // last RTT; kept separately because Reconnecting events carry none
	flash     string
	actions   Actions
}

// New builds a model over store.
func New(store *inspect.Store, info Info) Model {
	return Model{store: store, info: info, width: 80, height: 24}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return tick() }

// SelectedID is the ID of the highlighted exchange, or 0.
func (m Model) SelectedID() int {
	if rows := m.visible(); m.cursor < len(rows) {
		return rows[m.cursor].ID
	}
	return 0
}

func (m Model) visible() []inspect.Exchange { return m.rows }

// refresh reloads rows from the store, keeping the selection on the same
// exchange unless the cursor was at the top (then it follows the newest).
func (m *Model) refresh() {
	sel, follow := m.SelectedID(), m.cursor == 0
	m.rows = m.store.List()
	m.cursor = 0
	if follow {
		return
	}
	for i, ex := range m.visible() {
		if ex.ID == sel {
			m.cursor = i
			return
		}
	}
}

func (m *Model) move(delta int) {
	n := len(m.visible())
	m.cursor = min(max(m.cursor+delta, 0), max(n-1, 0))
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		if !m.paused {
			m.refresh()
		}
		return m, tick()
	case StoreEventMsg:
		if m.paused {
			if inspect.EventKind(msg.Kind) == inspect.Added && msg.ID != 0 {
				m.pendingNew++
			}
			return m, nil
		}
		m.refresh()
	case ClientEventMsg:
		m.conn, m.connected = client.Event(msg), true
		if msg.URL != "" {
			m.info.PublicURL = msg.URL
		}
		if msg.Err != nil {
			m.flash = styleBad.Render("✕ " + msg.Err.Error())
		} else if msg.Kind == client.Online {
			m.flash = ""
		}
		if msg.Kind == client.Online && msg.RTT > 0 {
			m.rtt = msg.RTT
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.move(len(m.visible()))
	case "p":
		m.paused = !m.paused
		if !m.paused {
			m.pendingNew = 0
			m.refresh()
		}
	}
	return m, nil
}

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.listView())
	v.AltScreen = true
	v.WindowTitle = "burrow · " + m.info.PublicURL
	return v
}
