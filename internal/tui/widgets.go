package tui

import (
	"strings"

	"conf/internal/term"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// RenderProgressBar renders a filled/empty bar for percent clamped to 0..100.
func RenderProgressBar(percent, width int, p term.Palette) string {
	if width <= 0 {
		return ""
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}

	filled := (percent*width + 50) / 100
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	empty := width - filled

	var b strings.Builder
	if filled > 0 {
		b.WriteString(p.Accent(strings.Repeat("█", filled)))
	}
	if empty > 0 {
		b.WriteString(p.Dim(strings.Repeat("░", empty)))
	}
	return b.String()
}

// Truncate performs ANSI-aware truncation to at most width terminal cells.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// PadRight pads s with trailing spaces to reach width terminal cells using
// ANSI-aware width measurement.
func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}
