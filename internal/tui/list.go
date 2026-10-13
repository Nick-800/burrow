package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/Nick-800/burrow/internal/inspect"
)

const (
	wMark   = 2
	wTime   = 10
	wMethod = 8
	wStatus = 8
	wDur    = 8
	wSize   = 7
)

func (m Model) pathWidth() int {
	return max(10, m.width-wMark-wTime-wMethod-wStatus-wDur-wSize-1)
}

func (m Model) columnHeader() string {
	return styleHeader.Render(fmt.Sprintf("%*s%-*s%-*s%-*s%*s%*s%*s",
		wMark, "", wTime, "TIME", wMethod, "METHOD", m.pathWidth(), "PATH",
		wStatus, "STATUS", wDur, "DUR", wSize, "SIZE"))
}

// listRows renders the visible slice of rows, keeping the cursor in view.
func (m Model) listRows(n int) []string {
	rows := m.visible()
	start := 0
	if m.cursor >= n {
		start = m.cursor - n + 1
	}
	out := make([]string, 0, n)
	for i := start; i < len(rows) && len(out) < n; i++ {
		out = append(out, m.row(rows[i], i == m.cursor))
	}
	return out
}

func (m Model) row(ex inspect.Exchange, selected bool) string {
	mark := "  "
	switch {
	case selected:
		mark = styleKey.Render("▸ ")
	case ex.ReplayOf != 0:
		mark = styleDim.Render("↻ ")
	}
	path := ex.URL
	switch {
	case ex.ReplayOf != 0:
		path += fmt.Sprintf("  (replay #%d)", ex.ReplayOf)
	case ex.Upgraded:
		path += "  (websocket)"
	}
	pw := m.pathWidth()
	path = ansi.Truncate(path, pw-1, "…")

	status, dur, size := "…", "", ""
	if ex.Done {
		status = fmt.Sprint(ex.Status)
		dur = fmtDuration(ex.Duration)
		size = fmtSize(ex.RespBodySize)
	}
	line := fmt.Sprintf("%-*s%-*s%-*s", wTime, ex.Start.Format("15:04:05"), wMethod, ex.Method, pw, path)
	if selected {
		line = styleSelected.Render(line)
	}
	return mark + line +
		statusStyle(ex.Status).Render(fmt.Sprintf("%*s", wStatus, status)) +
		fmt.Sprintf("%*s%*s", wDur, dur, wSize, size)
}

func (m Model) listView() string {
	n := max(1, m.height-5)
	lines := []string{m.header(), m.rule(), m.columnHeader()}
	rows := m.listRows(n)
	if len(rows) == 0 {
		rows = []string{styleDim.Render("  waiting for requests…")}
	}
	lines = append(lines, rows...)
	for len(lines) < n+3 {
		lines = append(lines, "")
	}
	bottom := m.helpLine(listHelp)
	switch {
	case m.mode == modeFilter:
		bottom = " " + m.filterIn.View()
	case m.filterRaw != "":
		bottom = " " + styleWarn.Render("filter: "+m.filterRaw) + styleDim.Render("  (/ to edit, esc in filter to clear)")
	}
	lines = append(lines, m.rule(), bottom)
	return strings.Join(lines, "\n")
}

func (m Model) rule() string { return styleDim.Render(strings.Repeat("─", max(1, m.width))) }

var listHelp = [][2]string{
	{"enter", "details"},
	{"r", "replay"},
	{"e", "edit & resend"},
	{"c", "copy curl"},
	{"/", "filter"},
	{"p", "pause"},
	{"q", "quit"},
}

func (m Model) helpLine(items [][2]string) string {
	if m.flash != "" {
		return " " + m.flash
	}
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = styleKey.Render(it[0]) + " " + styleDim.Render(it[1])
	}
	return " " + strings.Join(parts, "  ")
}
