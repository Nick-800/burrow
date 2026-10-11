package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/Nick-800/burrow/internal/client"
)

// header renders the top line: brand, URL → target, and connection state.
func (m Model) header() string {
	left := styleBrand.Render(" burrow ") + " " + m.info.PublicURL + styleDim.Render(" → ") + m.info.Target
	right := m.connState()
	if m.paused {
		right = styleWarn.Render(fmt.Sprintf("paused (%d new)", m.pendingNew)) + "  " + right
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 1
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) connState() string {
	if !m.connected {
		return styleWarn.Render("◌ connecting")
	}
	switch m.conn.Kind {
	case client.Reconnecting:
		return styleWarn.Render(fmt.Sprintf("◌ reconnecting (%d)", m.conn.Attempt))
	case client.Offline:
		return styleBad.Render("✕ offline")
	case client.Replaced:
		return styleBad.Render("✕ replaced by another client")
	default:
		s := styleOnline.Render("● online")
		if m.rtt > 0 {
			s += "  " + styleDim.Render(fmtDuration(m.rtt))
		}
		return s
	}
}

func fmtDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func fmtSize(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%dB", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1fK", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	}
}
