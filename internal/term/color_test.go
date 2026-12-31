package term_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"

	"conf/internal/term"
)

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectProfileNonTTYIsAscii(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	env := mapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectProfile(&buf, env, "auto"); got != colorprofile.ASCII {
		t.Fatalf("expected colorprofile.ASCII for non-TTY buffer, got %v", got)
	}
}

func TestDetectProfileAlwaysRespectsCapabilities(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		env  map[string]string
		want colorprofile.Profile
	}{
		{"truecolor env", map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, colorprofile.TrueColor},
		{"24bit env", map[string]string{"TERM": "xterm", "COLORTERM": "24bit"}, colorprofile.TrueColor},
		{"direct term", map[string]string{"TERM": "xterm-direct"}, colorprofile.TrueColor},
		{"256color term", map[string]string{"TERM": "xterm-256color"}, colorprofile.ANSI256},
		{"ghostty term", map[string]string{"TERM": "xterm-ghostty"}, colorprofile.ANSI256},
		{"basic xterm", map[string]string{"TERM": "xterm"}, colorprofile.ANSI},
		{"linux console", map[string]string{"TERM": "linux"}, colorprofile.ANSI},
		{"dumb with always", map[string]string{"TERM": "dumb"}, colorprofile.ANSI},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			got := term.DetectProfile(&buf, mapEnv(tc.env), "always")
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDetectProfileNever(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	env := mapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectProfile(&buf, env, "never"); got != colorprofile.ASCII {
		t.Fatalf("expected colorprofile.ASCII for mode=never, got %v", got)
	}
}

func TestValidateColorMode(t *testing.T) {
	t.Parallel()
	valid := []string{
		"auto", "AUTO", " auto ",
		"always", "Always", "on", "true", "1",
		"never", "Never", "off", "false", "0",
	}
	for _, m := range valid {
		if err := term.ValidateColorMode(m); err != nil {
			t.Errorf("ValidateColorMode(%q) returned unexpected error: %v", m, err)
		}
	}

	invalid := []string{"", " ", "yes", "no", "maybe", "256", "truecolor"}
	for _, m := range invalid {
		if err := term.ValidateColorMode(m); err == nil {
			t.Errorf("ValidateColorMode(%q) expected error, got nil", m)
		}
	}
}

func TestDetectProfileDoesNotLeakProcessEnv(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	// Process NO_COLOR=1 must NOT affect DetectProfile when injected getenv omits NO_COLOR.
	t.Setenv("NO_COLOR", "1")
	env := mapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectProfile(devNull, env, "auto"); got != colorprofile.TrueColor {
		t.Fatalf("expected colorprofile.TrueColor ignoring process NO_COLOR, got %v", got)
	}

	// Injected NO_COLOR must disable color in auto mode even when process NO_COLOR is unset.
	t.Setenv("NO_COLOR", "")
	envNoColor := mapEnv(map[string]string{"NO_COLOR": "1", "TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectProfile(devNull, envNoColor, "auto"); got != colorprofile.ASCII {
		t.Fatalf("expected colorprofile.ASCII for injected NO_COLOR, got %v", got)
	}

	// Injected TERM=dumb must disable color in auto mode.
	envDumb := mapEnv(map[string]string{"TERM": "dumb"})
	if got := term.DetectProfile(devNull, envDumb, "auto"); got != colorprofile.ASCII {
		t.Fatalf("expected colorprofile.ASCII for injected TERM=dumb, got %v", got)
	}
}

func TestPalettePlainAndColored(t *testing.T) {
	t.Parallel()
	plain := term.Plain()
	if got := plain.OK("active"); got != "active" {
		t.Fatalf("plain palette should not add escapes, got %q", got)
	}

	var buf bytes.Buffer
	tc := term.NewPaletteWithProfile(&buf, colorprofile.TrueColor)
	if got := tc.OK("active"); !strings.Contains(got, "\x1b[38;2;") || !strings.HasSuffix(got, "\x1b[m") {
		t.Fatalf("expected truecolor ANSI sequence, got %q", got)
	}

	c256 := term.NewPaletteWithProfile(&buf, colorprofile.ANSI256)
	if got := c256.Header("audio"); !strings.Contains(got, "38;5;") {
		t.Fatalf("expected 256-color ANSI sequence, got %q", got)
	}

	c16 := term.NewPaletteWithProfile(&buf, colorprofile.ANSI)
	if got := c16.Err("fail"); !strings.Contains(got, "31m") {
		t.Fatalf("expected ANSI-16 sequence, got %q", got)
	}
}

func TestPadPreservesAlignment(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	p := term.NewPaletteWithProfile(&buf, colorprofile.ANSI)
	got := term.Pad("wpctl", 10, p.Accent)
	if !strings.Contains(got, "wpctl     ") || !strings.Contains(got, "\x1b[") {
		t.Fatalf("expected padded styled string, got %q", got)
	}
}
