package term_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/colorprofile"

	"conf/internal/term"
)

func TestTablePlainAndAligned(t *testing.T) {
	t.Parallel()
	p := term.Plain()
	out := p.Table(
		[]string{"ID", "NAME"},
		[][]string{
			{"4", "Mouse"},
			{"12", "Keyboard"},
		},
		term.RightAlign(0),
	)
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("plain table must not contain ANSI escapes, got:\n%s", out)
	}
	if !strings.Contains(out, "╭") || !strings.Contains(out, "╰") || !strings.Contains(out, "╮") || !strings.Contains(out, "╯") {
		t.Fatalf("expected intact rounded border characters, got:\n%s", out)
	}
	if !strings.Contains(out, " 4 ") || !strings.Contains(out, "12 ") {
		t.Fatalf("expected right-aligned ID column, got:\n%s", out)
	}
}

func TestTableKeepsCompactWhenUnderWidth(t *testing.T) {
	t.Parallel()
	p := term.Plain()
	out := p.Table(
		[]string{"ID", "NAME"},
		[][]string{{"4", "Mouse"}},
		term.WithWidth(100),
	)
	firstLine, _, _ := strings.Cut(out, "\n")
	if len([]rune(firstLine)) > 30 {
		t.Fatalf("expected compact table not stretched to 100 cols, got %d cols:\n%s", len([]rune(firstLine)), out)
	}
}

func TestTableColoredAndWrapped(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	p := term.NewPaletteWithProfile(&buf, colorprofile.TrueColor)
	out := p.Table(
		[]string{"NAME", "DETAILS"},
		[][]string{
			{p.OKBold("wpctl"), "wpctl connected to PipeWire/WirePlumber audio server"},
			{p.Dim("amixer"), "amixer Master control available"},
		},
		term.WithWidth(44),
	)
	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("expected ANSI escapes in colored table, got:\n%s", out)
	}
	if !strings.Contains(out, "wpctl") || !strings.Contains(out, "amixer") {
		t.Fatalf("expected row content, got:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 6 {
		t.Fatalf("expected long row to wrap onto multiple lines, got:\n%s", out)
	}
	for i, line := range lines {
		plain := ansi.Strip(line)
		if !strings.HasSuffix(plain, "╮") && !strings.HasSuffix(plain, "│") && !strings.HasSuffix(plain, "┤") && !strings.HasSuffix(plain, "╯") {
			t.Errorf("line %d lost its right border: %q", i, plain)
		}
	}
}

func TestTableKeepsRightBorderWhenSlightlyNarrowerThanNatural(t *testing.T) {
	t.Parallel()
	p := term.Plain()
	rows := [][]string{
		{"altwin:swap_lalt_lwin", "Alt and Win behavior", "Left Alt is swapped with Left Win"},
		{"caps:swapescape", "Caps Lock behavior", "Swap Esc and Caps Lock"},
	}
	for _, w := range []int{79, 80, 81, 82, 83, 84} {
		out := p.Table([]string{"OPTION", "CATEGORY", "EFFECT"}, rows, term.WithWidth(w))
		for i, line := range strings.Split(out, "\n") {
			plain := ansi.Strip(line)
			if !strings.HasSuffix(plain, "╮") && !strings.HasSuffix(plain, "│") && !strings.HasSuffix(plain, "┤") && !strings.HasSuffix(plain, "╯") {
				t.Errorf("width=%d line %d lost its right border: %q", w, i, plain)
			}
		}
	}
}

func TestTerminalWidthFromColumns(t *testing.T) {
	var buf bytes.Buffer
	t.Setenv("COLUMNS", "112")
	if got := term.TerminalWidth(&buf); got != 112 {
		t.Fatalf("got %d, want 112", got)
	}
	t.Setenv("COLUMNS", "")
	if got := term.TerminalWidth(&buf); got != 0 {
		t.Fatalf("expected 0 for non-TTY without COLUMNS, got %d", got)
	}
}

func TestTableNoWrapKeepsKeyColumnsIntact(t *testing.T) {
	t.Parallel()
	p := term.Plain()
	rows := [][]string{
		{"audio", "wpctl", "100", "ACTIVE", "wpctl connected to PipeWire/WirePlumber"},
		{"power", "powerprofilesctl", "100", "ACTIVE", "power-profiles-daemon active"},
	}
	out := p.Table(
		[]string{"DOMAIN", "TOOL", "PRI", "STATUS", "DETAILS"},
		rows,
		term.RightAlign(2),
		term.NoWrap(0, 1, 2, 3),
		term.WithWidth(80),
	)
	if !strings.Contains(out, "powerprofilesctl") {
		t.Fatalf("expected powerprofilesctl on one line, got:\n%s", out)
	}
	for i, line := range strings.Split(out, "\n") {
		plain := ansi.Strip(line)
		if !strings.HasSuffix(plain, "╮") && !strings.HasSuffix(plain, "│") && !strings.HasSuffix(plain, "┤") && !strings.HasSuffix(plain, "╯") {
			t.Errorf("line %d lost its right border: %q", i, plain)
		}
	}
}
