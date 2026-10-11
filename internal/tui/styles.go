package tui

import "charm.land/lipgloss/v2"

var (
	colAccent = lipgloss.Color("#E0A96D")
	colDim    = lipgloss.Color("#8A8076")
	colGreen  = lipgloss.Color("#8FBF6A")
	colCyan   = lipgloss.Color("#6FB7C4")
	colYellow = lipgloss.Color("#E5C15C")
	colRed    = lipgloss.Color("#E06C5F")

	styleBrand    = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	styleDim      = lipgloss.NewStyle().Foreground(colDim)
	styleHeader   = lipgloss.NewStyle().Bold(true).Foreground(colDim)
	styleSelected = lipgloss.NewStyle().Bold(true)
	styleOnline   = lipgloss.NewStyle().Foreground(colGreen)
	styleWarn     = lipgloss.NewStyle().Foreground(colYellow)
	styleBad      = lipgloss.NewStyle().Foreground(colRed)
	styleKey      = lipgloss.NewStyle().Foreground(colAccent)
)

func statusStyle(code int) lipgloss.Style {
	switch {
	case code >= 500:
		return lipgloss.NewStyle().Foreground(colRed)
	case code >= 400:
		return lipgloss.NewStyle().Foreground(colYellow)
	case code >= 300:
		return lipgloss.NewStyle().Foreground(colCyan)
	case code >= 100:
		return lipgloss.NewStyle().Foreground(colGreen)
	default:
		return styleDim
	}
}
