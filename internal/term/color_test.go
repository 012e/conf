package term_test

import (
	"bytes"
	"strings"
	"testing"

	"conf/internal/term"
)

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectLevelNonTTYIsPlain(t *testing.T) {
	var buf bytes.Buffer
	env := mapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectLevel(&buf, env, "auto"); got != term.LevelNone {
		t.Fatalf("expected LevelNone for non-TTY buffer, got %v", got)
	}
}

func TestDetectLevelAlwaysRespectsCapabilities(t *testing.T) {
	var buf bytes.Buffer
	cases := []struct {
		name string
		env  map[string]string
		want term.Level
	}{
		{"truecolor env", map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, term.LevelTrueColor},
		{"24bit env", map[string]string{"TERM": "xterm", "COLORTERM": "24bit"}, term.LevelTrueColor},
		{"direct term", map[string]string{"TERM": "xterm-direct"}, term.LevelTrueColor},
		{"256color term", map[string]string{"TERM": "xterm-256color"}, term.Level256},
		{"ghostty term", map[string]string{"TERM": "xterm-ghostty"}, term.Level256},
		{"basic xterm", map[string]string{"TERM": "xterm"}, term.Level16},
		{"linux console", map[string]string{"TERM": "linux"}, term.Level16},
		{"dumb with always", map[string]string{"TERM": "dumb"}, term.Level16},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := term.DetectLevel(&buf, mapEnv(tc.env), "always")
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDetectLevelNever(t *testing.T) {
	var buf bytes.Buffer
	env := mapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"})
	if got := term.DetectLevel(&buf, env, "never"); got != term.LevelNone {
		t.Fatalf("expected LevelNone for mode=never, got %v", got)
	}
}

func TestPalettePlainAndColored(t *testing.T) {
	plain := term.Plain()
	if got := plain.OK("active"); got != "active" {
		t.Fatalf("plain palette should not add escapes, got %q", got)
	}

	tc := term.Palette{Level: term.LevelTrueColor}
	if got := tc.OK("active"); !strings.Contains(got, "\x1b[38;2;") || !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatalf("expected truecolor ANSI sequence, got %q", got)
	}

	c256 := term.Palette{Level: term.Level256}
	if got := c256.Header("audio"); !strings.Contains(got, "\x1b[1;38;5;") {
		t.Fatalf("expected 256-color ANSI sequence, got %q", got)
	}

	c16 := term.Palette{Level: term.Level16}
	if got := c16.Err("fail"); !strings.Contains(got, "\x1b[31m") {
		t.Fatalf("expected ANSI-16 sequence, got %q", got)
	}
}

func TestPadPreservesAlignment(t *testing.T) {
	p := term.Palette{Level: term.Level16}
	got := term.Pad("wpctl", 10, p.Accent)
	want := "\x1b[36mwpctl     \x1b[0m"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
