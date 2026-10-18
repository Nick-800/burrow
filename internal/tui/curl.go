package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Nick-800/burrow/internal/inspect"
)

// copyCurl puts exchange id's curl command on the clipboard, or shows it in
// a popup when there's no clipboard (no xclip, xsel or wl-copy).
func (m Model) copyCurl(id int) (tea.Model, tea.Cmd) {
	ex, ok := m.store.Get(id)
	if !ok {
		return m, nil
	}
	cmd := inspect.Curl(ex, m.info.PublicURL)
	if err := m.copy(cmd); err != nil {
		m.popup = popupState{from: m.mode, why: err.Error(), text: cmd}
		m.mode = modePopup
		return m, nil
	}
	return m.setFlash(styleOnline.Render("⧉ copied curl for #" + itoa(id)))
}

type popupState struct {
	from mode
	why  string
	text string
}

func (m Model) popupView() string {
	n := max(1, m.height-5)
	lines := []string{
		m.header(), m.rule(),
		styleWarn.Render(" Couldn't copy to the clipboard (" + sanitize(m.popup.why) + "). Copy it from here:"), "",
	}
	for _, l := range strings.Split(m.popup.text, "\n") {
		lines = append(lines, " "+sanitize(l))
	}
	for len(lines) < n+3 {
		lines = append(lines, "")
	}
	lines = append(lines, m.rule(), m.helpLine([][2]string{{"esc", "close"}}))
	return strings.Join(lines, "\n")
}
