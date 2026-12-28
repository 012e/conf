package term

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Canonical --color mode values.
const (
	ColorAuto   = "auto"
	ColorAlways = "always"
	ColorNever  = "never"
)

// ProfileName returns a human-readable name for a termenv color profile.
func ProfileName(p termenv.Profile) string {
	switch p {
	case termenv.TrueColor:
		return "truecolor"
	case termenv.ANSI256:
		return "ansi256"
	case termenv.ANSI:
		return "ansi16"
	default:
		return "none"
	}
}

// ValidateColorMode reports whether mode is a recognized --color value.
// Canonical values are auto, always, and never; on/true/1 alias always and
// off/false/0 alias never.
func ValidateColorMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ColorAuto, ColorAlways, ColorNever, "on", "off", "true", "false", "1", "0":
		return nil
	default:
		return fmt.Errorf("invalid --color mode %q (expected auto, always, or never)", mode)
	}
}

// DetectProfile determines the termenv color profile from writer TTY status,
// mode ("auto"|"always"|"never", or aliases on/true/1 and off/false/0), and
// environment variables (NO_COLOR, TERM, COLORTERM).
func DetectProfile(w io.Writer, getenv func(string) string, mode string) termenv.Profile {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ColorNever, "off", "false", "0":
		return termenv.Ascii
	case ColorAlways, "on", "true", "1":
		return detectCapability(getenv)
	default: // ColorAuto
		if !isTTY(w, getenv) {
			return termenv.Ascii
		}
		if getenv("NO_COLOR") != "" {
			return termenv.Ascii
		}
		t := strings.ToLower(strings.TrimSpace(getenv("TERM")))
		if t == "" || t == "dumb" {
			return termenv.Ascii
		}
		return detectCapability(getenv)
	}
}

func isTTY(w io.Writer, _ func(string) string) bool {
	return fileIsCharDevice(w)
}

func fileIsCharDevice(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func detectCapability(getenv func(string) string) termenv.Profile {
	ct := strings.ToLower(strings.TrimSpace(getenv("COLORTERM")))
	t := strings.ToLower(strings.TrimSpace(getenv("TERM")))

	if strings.Contains(ct, "truecolor") ||
		strings.Contains(ct, "24bit") ||
		strings.Contains(t, "-direct") {
		return termenv.TrueColor
	}
	if strings.Contains(t, "256color") ||
		strings.Contains(t, "ghostty") ||
		strings.Contains(t, "kitty") ||
		strings.Contains(t, "wezterm") ||
		strings.Contains(t, "alacritty") ||
		strings.Contains(t, "foot") {
		return termenv.ANSI256
	}
	return termenv.ANSI
}

// Palette renders semantic styles using Lipgloss bound to a detected termenv profile.
type Palette struct {
	Profile  termenv.Profile
	Renderer *lipgloss.Renderer

	header     lipgloss.Style
	accent     lipgloss.Style
	accentBold lipgloss.Style
	ok         lipgloss.Style
	okBold     lipgloss.Style
	warn       lipgloss.Style
	err        lipgloss.Style
	errBold    lipgloss.Style
	key        lipgloss.Style
	dim        lipgloss.Style
}

// NewPalette detects terminal color support for w and builds a Lipgloss Palette.
func NewPalette(w io.Writer, mode string) Palette {
	return NewPaletteWithProfile(w, DetectProfile(w, os.Getenv, mode))
}

// Plain returns a no-color Palette.
func Plain() Palette {
	return NewPaletteWithProfile(io.Discard, termenv.Ascii)
}

// NewPaletteWithProfile creates a Lipgloss Palette pinned to the given termenv profile.
func NewPaletteWithProfile(w io.Writer, profile termenv.Profile) Palette {
	r := lipgloss.NewRenderer(w)
	r.SetColorProfile(profile)

	return Palette{
		Profile:  profile,
		Renderer: r,
		header: r.NewStyle().Bold(true).Foreground(lipgloss.CompleteColor{
			TrueColor: "#7dcfff", ANSI256: "111", ANSI: "6",
		}),
		accent: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#2ac3de", ANSI256: "80", ANSI: "6",
		}),
		accentBold: r.NewStyle().Bold(true).Foreground(lipgloss.CompleteColor{
			TrueColor: "#2ac3de", ANSI256: "80", ANSI: "6",
		}),
		ok: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#9ece6a", ANSI256: "114", ANSI: "2",
		}),
		okBold: r.NewStyle().Bold(true).Foreground(lipgloss.CompleteColor{
			TrueColor: "#9ece6a", ANSI256: "114", ANSI: "2",
		}),
		warn: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#e0af68", ANSI256: "215", ANSI: "3",
		}),
		err: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#f7768e", ANSI256: "203", ANSI: "1",
		}),
		errBold: r.NewStyle().Bold(true).Foreground(lipgloss.CompleteColor{
			TrueColor: "#f7768e", ANSI256: "203", ANSI: "1",
		}),
		key: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#bb9af7", ANSI256: "147", ANSI: "4",
		}),
		dim: r.NewStyle().Foreground(lipgloss.CompleteColor{
			TrueColor: "#737aa2", ANSI256: "244", ANSI: "8",
		}),
	}
}

func (p Palette) ProfileName() string {
	return ProfileName(p.Profile)
}

func (p Palette) render(st lipgloss.Style, s string) string {
	if p.Profile == termenv.Ascii || s == "" {
		return s
	}
	return st.Render(s)
}

func (p Palette) Header(s string) string     { return p.render(p.header, s) }
func (p Palette) Accent(s string) string     { return p.render(p.accent, s) }
func (p Palette) AccentBold(s string) string { return p.render(p.accentBold, s) }
func (p Palette) OK(s string) string         { return p.render(p.ok, s) }
func (p Palette) OKBold(s string) string     { return p.render(p.okBold, s) }
func (p Palette) Warn(s string) string       { return p.render(p.warn, s) }
func (p Palette) Err(s string) string        { return p.render(p.err, s) }
func (p Palette) ErrBold(s string) string    { return p.render(p.errBold, s) }
func (p Palette) Key(s string) string        { return p.render(p.key, s) }
func (p Palette) Dim(s string) string        { return p.render(p.dim, s) }

// Pad right-pads s to width before applying style so ANSI sequences never break alignment.
func Pad(s string, width int, style func(string) string) string {
	padded := fmt.Sprintf("%-*s", width, s)
	if style == nil {
		return padded
	}
	return style(padded)
}
