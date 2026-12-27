package term

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Level represents the ANSI color capability of the output terminal.
type Level int

const (
	LevelNone Level = iota
	Level16
	Level256
	LevelTrueColor
)

func (l Level) String() string {
	switch l {
	case Level16:
		return "ansi16"
	case Level256:
		return "ansi256"
	case LevelTrueColor:
		return "truecolor"
	default:
		return "none"
	}
}

// IsTTY reports whether w is backed by a character device (terminal).
func IsTTY(w io.Writer) bool {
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

// DetectLevel determines the color level from output TTY status, mode ("auto"|"always"|"never"),
// and environment variables (NO_COLOR, COLORTERM, TERM).
func DetectLevel(w io.Writer, getenv func(string) string, mode string) Level {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "never", "off", "false", "0":
		return LevelNone
	case "always", "on", "true", "1":
		return detectCapability(getenv)
	default: // "auto"
		if !IsTTY(w) {
			return LevelNone
		}
		if getenv("NO_COLOR") != "" {
			return LevelNone
		}
		t := strings.ToLower(strings.TrimSpace(getenv("TERM")))
		if t == "" || t == "dumb" {
			return LevelNone
		}
		return detectCapability(getenv)
	}
}

func detectCapability(getenv func(string) string) Level {
	colorTerm := strings.ToLower(strings.TrimSpace(getenv("COLORTERM")))
	t := strings.ToLower(strings.TrimSpace(getenv("TERM")))

	if strings.Contains(colorTerm, "truecolor") ||
		strings.Contains(colorTerm, "24bit") ||
		strings.Contains(t, "-direct") {
		return LevelTrueColor
	}

	if strings.Contains(t, "256color") ||
		strings.Contains(t, "ghostty") ||
		strings.Contains(t, "kitty") ||
		strings.Contains(t, "wezterm") ||
		strings.Contains(t, "alacritty") ||
		strings.Contains(t, "foot") {
		return Level256
	}

	return Level16
}

// Palette renders semantic terminal styles at the detected color Level.
// When Level is LevelNone, every method returns the input string unchanged.
type Palette struct {
	Level Level
}

// NewPalette detects terminal color support for w and returns a matching Palette.
func NewPalette(w io.Writer, mode string) Palette {
	return Palette{Level: DetectLevel(w, os.Getenv, mode)}
}

// Plain returns a no-color Palette.
func Plain() Palette {
	return Palette{Level: LevelNone}
}

func (p Palette) wrap(code, s string) string {
	if p.Level == LevelNone || s == "" || code == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p Palette) Bold(s string) string {
	return p.wrap("1", s)
}

func (p Palette) Header(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("1;38;2;125;207;255", s)
	case Level256:
		return p.wrap("1;38;5;111", s)
	case Level16:
		return p.wrap("1;36", s)
	default:
		return s
	}
}

func (p Palette) Accent(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;42;195;222", s)
	case Level256:
		return p.wrap("38;5;80", s)
	case Level16:
		return p.wrap("36", s)
	default:
		return s
	}
}

func (p Palette) AccentBold(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("1;38;2;42;195;222", s)
	case Level256:
		return p.wrap("1;38;5;80", s)
	case Level16:
		return p.wrap("1;36", s)
	default:
		return s
	}
}

func (p Palette) OK(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;158;206;106", s)
	case Level256:
		return p.wrap("38;5;114", s)
	case Level16:
		return p.wrap("32", s)
	default:
		return s
	}
}

func (p Palette) OKBold(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("1;38;2;158;206;106", s)
	case Level256:
		return p.wrap("1;38;5;114", s)
	case Level16:
		return p.wrap("1;32", s)
	default:
		return s
	}
}

func (p Palette) Warn(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;224;175;104", s)
	case Level256:
		return p.wrap("38;5;215", s)
	case Level16:
		return p.wrap("33", s)
	default:
		return s
	}
}

func (p Palette) Err(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;247;118;142", s)
	case Level256:
		return p.wrap("38;5;203", s)
	case Level16:
		return p.wrap("31", s)
	default:
		return s
	}
}

func (p Palette) ErrBold(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("1;38;2;247;118;142", s)
	case Level256:
		return p.wrap("1;38;5;203", s)
	case Level16:
		return p.wrap("1;31", s)
	default:
		return s
	}
}

func (p Palette) Key(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;187;154;247", s)
	case Level256:
		return p.wrap("38;5;147", s)
	case Level16:
		return p.wrap("34", s)
	default:
		return s
	}
}

func (p Palette) Dim(s string) string {
	switch p.Level {
	case LevelTrueColor:
		return p.wrap("38;2;115;122;162", s)
	case Level256:
		return p.wrap("38;5;244", s)
	case Level16:
		return p.wrap("90", s)
	default:
		return s
	}
}

// Pad right-pads s to width bytes with spaces before applying style,
// preventing ANSI escape sequences from breaking column alignment.
func Pad(s string, width int, style func(string) string) string {
	padded := fmt.Sprintf("%-*s", width, s)
	if style == nil {
		return padded
	}
	return style(padded)
}
