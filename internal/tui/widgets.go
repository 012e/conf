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

	filled := max(min((percent*width+50)/100, width), 0)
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

// RenderKeyHints styles keyboard hint keys in cyan (Accent) and descriptions/separators in Dim.
func RenderKeyHints(hints string, p term.Palette) string {
	if p.Renderer == nil {
		p = term.Plain()
	}
	items := splitKeyHints(hints)
	if len(items) == 0 {
		return ""
	}
	rendered := make([]string, 0, len(items))
	for _, item := range items {
		key, desc, hasDesc := strings.Cut(item, " ")
		desc = strings.TrimSpace(desc)
		if hasDesc && desc != "" {
			rendered = append(rendered, p.Accent(key)+p.Dim(" "+desc))
		} else {
			rendered = append(rendered, p.Accent(key))
		}
	}
	return strings.Join(rendered, p.Dim(" • "))
}

func splitKeyHints(hints string) []string {
	var items []string
	chunks := strings.FieldsFunc(hints, func(r rune) bool {
		return r == '·' || r == '•'
	})
	for _, chunk := range chunks {
		rest := strings.TrimSpace(chunk)
		for rest != "" {
			idx := strings.Index(rest, "  ")
			if idx < 0 {
				items = append(items, rest)
				break
			}
			if part := strings.TrimSpace(rest[:idx]); part != "" {
				items = append(items, part)
			}
			rest = strings.TrimSpace(rest[idx+2:])
		}
	}
	return items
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

// StyleFocus renders text in AccentBold when focused and Dim otherwise.
func StyleFocus(text string, focused bool, p term.Palette) string {
	if p.Renderer == nil {
		p = term.Plain()
	}
	if focused {
		return p.AccentBold(text)
	}
	return p.Dim(text)
}

// SelectionCursor returns the selection marker for a row, styled by focus.
func SelectionCursor(selected, focused bool, p term.Palette) string {
	if !selected {
		return "  "
	}
	return StyleFocus("▸ ", focused, p)
}

// StyleSelected styles text according to focus when selected, leaving unselected text as-is.
func StyleSelected(text string, selected, focused bool, p term.Palette) string {
	if !selected {
		return text
	}
	return StyleFocus(text, focused, p)
}

// RenderSelectable prefixes label with a selection marker and styles it by focus when selected.
func RenderSelectable(label string, selected, focused bool, p term.Palette) string {
	if !selected {
		return "  " + label
	}
	return StyleFocus("▸ "+label, focused, p)
}

// RenderSectionHeader renders a section header with an active marker styled by focus.
func RenderSectionHeader(title string, active, focused bool, p term.Palette) string {
	if p.Renderer == nil {
		p = term.Plain()
	}
	if active {
		return StyleFocus("▸ "+title, focused, p)
	}
	return p.Dim("  " + title)
}
