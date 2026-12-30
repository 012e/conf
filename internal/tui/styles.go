package tui

import (
	"strings"

	"conf/internal/term"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type styles struct {
	palette term.Palette
}

func newStyles(p term.Palette) styles {
	if p.Renderer == nil {
		p = term.Plain()
	}
	return styles{palette: p}
}

func (s styles) plain() bool {
	return s.palette.Profile == termenv.Ascii || s.palette.Renderer == nil
}

func (s styles) divider(width int) string {
	if width <= 0 {
		return ""
	}
	line := strings.Repeat("─", width)
	return s.palette.Dim(line)
}

func (s styles) verticalDivider() string {
	return s.palette.Dim("│")
}

func (s styles) sidebarItem(label string, active, focused bool, width int) string {
	prefix := "  "
	if active {
		prefix = "▸ "
	}
	content := PadRight(Truncate(prefix+label, width), width)

	if s.plain() {
		if active && focused {
			return PadRight(Truncate("> "+label, width), width)
		}
		return content
	}

	switch {
	case active && focused:
		st := s.palette.Renderer.NewStyle().
			Bold(true).
			Foreground(lipgloss.CompleteColor{
				TrueColor: "#2ac3de", ANSI256: "80", ANSI: "6",
			})
		return st.Render(content)
	case active:
		return s.palette.AccentBold(content)
	default:
		return s.palette.Dim(content)
	}
}

func (s styles) notificationLine(n Notification, width int) string {
	text := strings.ReplaceAll(n.Text, "\r\n", " ")
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.ReplaceAll(text, "\r", " ")
	clipped := PadRight(Truncate(text, width), width)
	switch n.Kind {
	case NotificationError:
		return s.palette.Err(clipped)
	case NotificationInfo:
		return s.palette.Accent(clipped)
	default:
		return s.palette.OK(clipped)
	}
}

func (s styles) helpLine(hints string, width int) string {
	return PadRight(Truncate(RenderKeyHints(hints, s.palette), width), width)
}

func (s styles) dimLine(text string, width int) string {
	return s.palette.Dim(PadRight(Truncate(text, width), width))
}
