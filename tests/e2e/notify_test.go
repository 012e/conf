//go:build e2e

package e2e

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNotifyPauseAndClose(t *testing.T) {
	t.Parallel() // sole dunst mutator
	requireEnv(t, "DBUS_SESSION_BUS_ADDRESS")
	if de := e2eDE(); de == "gnome" || de == "kde" {
		if _, err := exec.LookPath("dunstctl"); err != nil {
			t.Skipf("dunstctl not installed in %s session", de)
		}
		if err := exec.CommandContext(t.Context(), "dunstctl", "is-paused").Run(); err != nil {
			t.Skipf("dunst daemon not active in %s session: %v", de, err)
		}
	}
	requireTool(t, "dunstctl")
	_, env := isolatedConfigOpts(t)

	// Confirm dunst is reachable.
	if err := exec.CommandContext(t.Context(), "dunstctl", "is-paused").Run(); err != nil {
		t.Skipf("dunst daemon not reachable: %v", err)
	}

	orig := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "get"}, env...).Stdout)
	t.Cleanup(func() {
		mode := "resume"
		if orig["paused"] {
			mode = "pause"
		}
		_ = runConf(t, []string{"notify", mode}, env...)
	})

	on := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "pause"}, env...).Stdout)
	if !on["paused"] {
		t.Fatalf("expected paused=true after 'pause', got %v", on)
	}
	onText := mustRunConf(t, []string{"notify", "get"}, env...)
	if !strings.Contains(onText.Stdout, "paused") {
		t.Errorf("expected 'paused' in text output, got %q", onText.Stdout)
	}

	tog := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "toggle"}, env...).Stdout)
	if tog["paused"] {
		t.Fatalf("expected paused=false after 'toggle', got %v", tog)
	}

	off := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "resume"}, env...).Stdout)
	if off["paused"] {
		t.Fatalf("expected paused=false after 'resume', got %v", off)
	}
	offText := mustRunConf(t, []string{"notify", "get"}, env...)
	if !strings.Contains(offText.Stdout, "active") {
		t.Errorf("expected 'active' in text output, got %q", offText.Stdout)
	}

	// If notify-send is installed, emit a real notification before clearing all.
	if _, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.CommandContext(t.Context(), "notify-send", "conf-e2e", "hello from e2e test").Run()
	}

	clearRes := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "clear"}, env...).Stdout)
	if !clearRes["cleared"] {
		t.Fatalf("expected cleared=true, got %v", clearRes)
	}
	clearText := mustRunConf(t, []string{"notify", "clear"}, env...)
	if !strings.Contains(clearText.Stdout, "cleared all notifications") {
		t.Errorf("unexpected clear text output: %q", clearText.Stdout)
	}
}
