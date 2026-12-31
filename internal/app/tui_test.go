package app

import (
	"bytes"
	"strings"
	"testing"

	"conf/internal/config"
)

func TestTUICmdRejectsJSON(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "--json"})
	if code != 2 {
		t.Fatalf("Execute(tui --json) exit code = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--json") {
		t.Errorf("expected stderr to mention --json, got %q", errBuf.String())
	}
}

func TestTUICmdRejectsUnknownTab(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "foo"})
	if code != 2 {
		t.Fatalf("Execute(tui foo) exit code = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "display") {
		t.Errorf("expected stderr to list available tab \"display\", got %q", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "bluetooth") {
		t.Errorf("expected stderr to list available tab \"bluetooth\", got %q", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "wifi") {
		t.Errorf("expected stderr to list available tab \"wifi\", got %q", errBuf.String())
	}
}

func TestTUICmdRejectsExtraArgs(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "display", "wifi"})
	if code != 2 {
		t.Fatalf("Execute(tui display wifi) exit code = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
}

func TestTUICmdRejectsRemovedTabFlag(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "--tab", "display"})
	if code != 2 {
		t.Fatalf("Execute(tui --tab display) exit code = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--tab") {
		t.Errorf("expected stderr to mention --tab, got %q", errBuf.String())
	}
}

func TestTUICmdRequiresInteractiveTerminal(t *testing.T) {
	t.Parallel()
	for _, tabID := range []string{"display", "bluetooth", "wifi"} {
		var out, errBuf bytes.Buffer
		a := New(config.Default(), "", nil, &out, &errBuf)
		code := a.Execute([]string{"tui", tabID})
		if code != 1 {
			t.Fatalf("Execute(tui %s) exit code = %d, want 1 (stderr: %s)", tabID, code, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "interactive terminal") {
			t.Errorf("expected stderr to mention interactive terminal for %s, got %q", tabID, errBuf.String())
		}
	}
}

func TestTUICmdTabCompletion(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"__complete", "tui", ""})
	if code != 0 {
		t.Fatalf("Execute(__complete tui \"\") exit code = %d (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "display") {
		t.Errorf("expected tab completion output to include \"display\", got %q", out.String())
	}
	if !strings.Contains(out.String(), "bluetooth") {
		t.Errorf("expected tab completion output to include \"bluetooth\", got %q", out.String())
	}
	if !strings.Contains(out.String(), "wifi") {
		t.Errorf("expected tab completion output to include \"wifi\", got %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = a.Execute([]string{"__complete", "tui", "display", ""})
	if code != 0 {
		t.Fatalf("Execute(__complete tui display \"\") exit code = %d (stderr: %s)", code, errBuf.String())
	}
	if strings.Contains(out.String(), "display") || strings.Contains(out.String(), "bluetooth") || strings.Contains(out.String(), "wifi") {
		t.Errorf("expected no tab completions for second positional arg, got %q", out.String())
	}
}
