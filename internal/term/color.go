package term

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// Canonical --color mode values.
const (
	ColorAuto   = "auto"
	ColorAlways = "always"
	ColorNever  = "never"
)

// ProfileName returns a human-readable name for a colorprofile color profile.
func ProfileName(p colorprofile.Profile) string {
	switch p {
	case colorprofile.TrueColor:
		return "truecolor"
	case colorprofile.ANSI256:
		return "ansi256"
	case colorprofile.ANSI:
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

// DetectProfile determines the colorprofile color profile from writer TTY status,
// mode ("auto"|"always"|"never", or aliases on/true/1 and off/false/0), and
// environment variables (NO_COLOR, TERM, COLORTERM).
func DetectProfile(w io.Writer, getenv func(string) string, mode string) colorprofile.Profile {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ColorNever, "off", "false", "0":
		return colorprofile.ASCII
	case ColorAlways, "on", "true", "1":
		return detectCapability(getenv)
	default: // ColorAuto
		if !isTTY(w, getenv) {
			return colorprofile.ASCII
		}
		if getenv("NO_COLOR") != "" {
			return colorprofile.ASCII
		}
		t := strings.ToLower(strings.TrimSpace(getenv("TERM")))
		if t == "" || t == "dumb" {
			return colorprofile.ASCII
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

func detectCapability(getenv func(string) string) colorprofile.Profile {
	ct := strings.ToLower(strings.TrimSpace(getenv("COLORTERM")))
	t := strings.ToLower(strings.TrimSpace(getenv("TERM")))

	if strings.Contains(ct, "truecolor") ||
		strings.Contains(ct, "24bit") ||
		strings.Contains(t, "-direct") {
		return colorprofile.TrueColor
	}
	if strings.Contains(t, "256color") ||
		strings.Contains(t, "ghostty") ||
		strings.Contains(t, "kitty") ||
		strings.Contains(t, "wezterm") ||
		strings.Contains(t, "alacritty") ||
		strings.Contains(t, "foot") {
		return colorprofile.ANSI256
	}
	return colorprofile.ANSI
}

// Palette renders semantic styles using Lipgloss bound to a detected colorprofile profile.
type Palette struct {
	Profile     colorprofile.Profile
	initialized bool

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
	return NewPaletteWithProfile(io.Discard, colorprofile.ASCII)
}

// NewPaletteWithProfile creates a Lipgloss Palette pinned to the given colorprofile profile.
func NewPaletteWithProfile(_ io.Writer, profile colorprofile.Profile) Palette {
	complete := lipgloss.Complete(profile)
	fg := func(ansi, ansi256, truecolor string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(complete(
			lipgloss.Color(ansi),
			lipgloss.Color(ansi256),
			lipgloss.Color(truecolor),
		))
	}

	return Palette{
		Profile:     profile,
		initialized: true,
		header:      fg("6", "111", "#7dcfff").Bold(true),
		accent:      fg("6", "80", "#2ac3de"),
		accentBold:  fg("6", "80", "#2ac3de").Bold(true),
		ok:          fg("2", "114", "#9ece6a"),
		okBold:      fg("2", "114", "#9ece6a").Bold(true),
		warn:        fg("3", "215", "#e0af68"),
		err:         fg("1", "203", "#f7768e"),
		errBold:     fg("1", "203", "#f7768e").Bold(true),
		key:         fg("4", "147", "#bb9af7"),
		dim:         fg("8", "244", "#737aa2"),
	}
}

// IsZero reports whether the Palette is an uninitialized zero value.
func (p Palette) IsZero() bool {
	return !p.initialized
}

// IsPlain reports whether ANSI styling is disabled for this Palette.
func (p Palette) IsPlain() bool {
	return !p.initialized || p.Profile <= colorprofile.ASCII
}

func (p Palette) ProfileName() string {
	return ProfileName(p.Profile)
}

func (p Palette) render(st lipgloss.Style, s string) string {
	if p.IsPlain() || s == "" {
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
