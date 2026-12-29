package app

import (
	"bytes"
	"strings"
	"testing"

	"conf/internal/config"
)

func TestTUICmdRejectsJSON(t *testing.T) {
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
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "--tab", "foo"})
	if code != 2 {
		t.Fatalf("Execute(tui --tab foo) exit code = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "display") {
		t.Errorf("expected stderr to list available tab \"display\", got %q", errBuf.String())
	}
}

func TestTUICmdRequiresInteractiveTerminal(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"tui", "--tab", "display"})
	if code != 1 {
		t.Fatalf("Execute(tui --tab display) exit code = %d, want 1 (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "interactive terminal") {
		t.Errorf("expected stderr to mention interactive terminal, got %q", errBuf.String())
	}
}

func TestTUICmdTabCompletion(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	code := a.Execute([]string{"__complete", "tui", "--tab", ""})
	if code != 0 {
		t.Fatalf("Execute(__complete tui --tab \"\") exit code = %d (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "display") {
		t.Errorf("expected tab completion output to include \"display\", got %q", out.String())
	}
}
