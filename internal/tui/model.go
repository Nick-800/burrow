// Package tui is burrow's terminal request inspector.
package tui

import (
	"strconv"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/atotto/clipboard"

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
	flashSeq  int
	actions   Actions
	edit      editState
	popup     popupState
	copy      func(string) error

	mode      mode
	detail    detailState
	filter    filter
	filterIn  textinput.Model
	filterRaw string
}

type mode int

const (
	modeList mode = iota
	modeDetail
	modeFilter
	modePopup
)

func itoa(n int) string { return strconv.Itoa(n) }

// New builds a model over store.
func New(store *inspect.Store, info Info) Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "method, status (404, 5xx) or text"
	return Model{store: store, info: info, width: 80, height: 24, filterIn: ti, copy: clipboard.WriteAll}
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

func (m Model) visible() []inspect.Exchange {
	if len(m.filter.tokens) == 0 {
		return m.rows
	}
	out := make([]inspect.Exchange, 0, len(m.rows))
	for _, ex := range m.rows {
		if m.filter.match(ex) {
			out = append(out, ex)
		}
	}
	return out
}

// refresh reloads rows from the store, keeping the selection on the same
// exchange unless the cursor was at the top (then it follows the newest).
func (m *Model) refresh() {
	if m.mode == modeDetail {
		if ex, ok := m.store.Get(m.detail.id); ok {
			m.detail.ex = ex
		}
	}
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
		switch {
		case msg.Err != nil:
			m.flash = styleBad.Render("✕ " + msg.Err.Error())
		case msg.Kind == client.Online && msg.RTT == 0:
			m.flash = ""
		}
		if msg.Kind == client.Online && msg.RTT > 0 {
			m.rtt = msg.RTT
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case clearFlashMsg:
		if msg.seq == m.flashSeq {
			m.flash = ""
		}
	case actionDoneMsg:
		return m.setFlash(msg.text)
	case editorDoneMsg:
		return m.finishEdit(msg)
	case editSentMsg:
		return m.editSent(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.mode {
	case modePopup:
		if s := msg.String(); s == "esc" || s == "q" || s == "enter" {
			m.mode = m.popup.from
		}
		return m, nil
	case modeFilter:
		return m.filterKey(msg)
	case modeDetail:
		return m.detailKey(msg)
	}
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "enter":
		if id := m.SelectedID(); id != 0 {
			if ex, ok := m.store.Get(id); ok {
				m.mode, m.detail = modeDetail, detailState{id: id, ex: ex}
			}
		}
	case "r":
		return m.replay(m.SelectedID())
	case "e":
		return m.startEdit(m.SelectedID())
	case "c":
		return m.copyCurl(m.SelectedID())
	case "/":
		m.mode = modeFilter
		m.filterIn.SetValue(m.filterRaw)
		m.filterIn.CursorEnd()
		return m, m.filterIn.Focus()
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

func (m Model) filterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		m.mode = modeList
		m.filterIn.Blur()
		return m, nil
	case "esc":
		m.mode, m.filterRaw, m.filter = modeList, "", filter{}
		m.filterIn.Blur()
		m.filterIn.Reset()
		m.cursor = 0
		return m, nil
	}
	var cmd tea.Cmd
	m.filterIn, cmd = m.filterIn.Update(msg)
	m.filterRaw = m.filterIn.Value()
	m.filter = parseFilter(m.filterRaw)
	m.cursor = 0
	return m, cmd
}

func (m Model) detailKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.mode = modeList
	case "r":
		return m.replay(m.detail.id)
	case "e":
		return m.startEdit(m.detail.id)
	case "c":
		return m.copyCurl(m.detail.id)
	case "tab", "shift+tab", "left", "right", "h", "l":
		m.detail.tab = 1 - m.detail.tab
		m.detail.scroll = 0
	case "j", "down":
		m.detail.scroll = min(m.detail.scroll+1, m.maxScroll())
	case "k", "up":
		m.detail.scroll = max(m.detail.scroll-1, 0)
	case "pgdown", "space", "f":
		m.detail.scroll = min(m.detail.scroll+m.detailHeight(), m.maxScroll())
	case "pgup", "b":
		m.detail.scroll = max(m.detail.scroll-m.detailHeight(), 0)
	case "g", "home":
		m.detail.scroll = 0
	case "G", "end":
		m.detail.scroll = m.maxScroll()
	}
	return m, nil
}

// View implements tea.Model.
func (m Model) View() tea.View {
	content := m.listView()
	switch m.mode {
	case modeDetail:
		content = m.detailView()
	case modePopup:
		content = m.popupView()
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "burrow · " + m.info.PublicURL
	return v
}
