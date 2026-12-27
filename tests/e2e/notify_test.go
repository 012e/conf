//go:build e2e

package e2e

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNotifyPauseAndClose(t *testing.T) {
	requireEnv(t, "DBUS_SESSION_BUS_ADDRESS")
	requireTool(t, "dunstctl")
	_, env := isolatedConfigOpts(t)

	// Confirm dunst is reachable.
	if err := exec.Command("dunstctl", "is-paused").Run(); err != nil {
		t.Skipf("dunst daemon not reachable: %v", err)
	}

	orig := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "pause", "get"}, env...).Stdout)
	t.Cleanup(func() {
		mode := "off"
		if orig["paused"] {
			mode = "on"
		}
		_ = runConf(t, []string{"notify", "pause", mode}, env...)
	})

	on := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "pause", "on"}, env...).Stdout)
	if !on["paused"] {
		t.Fatalf("expected paused=true after 'on', got %v", on)
	}
	onText := mustRunConf(t, []string{"notify", "pause", "get"}, env...)
	if !strings.Contains(onText.Stdout, "paused") {
		t.Errorf("expected 'paused' in text output, got %q", onText.Stdout)
	}

	tog := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "pause", "toggle"}, env...).Stdout)
	if tog["paused"] {
		t.Fatalf("expected paused=false after 'toggle', got %v", tog)
	}

	off := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "pause", "off"}, env...).Stdout)
	if off["paused"] {
		t.Fatalf("expected paused=false after 'off', got %v", off)
	}
	offText := mustRunConf(t, []string{"notify", "pause", "get"}, env...)
	if !strings.Contains(offText.Stdout, "active") {
		t.Errorf("expected 'active' in text output, got %q", offText.Stdout)
	}

	// If notify-send is installed, emit a real notification before closing all.
	if _, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command("notify-send", "conf-e2e", "hello from e2e test").Run()
	}

	closeRes := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "notify", "close"}, env...).Stdout)
	if !closeRes["closed_all"] {
		t.Fatalf("expected closed_all=true, got %v", closeRes)
	}
	closeText := mustRunConf(t, []string{"notify", "close"}, env...)
	if !strings.Contains(closeText.Stdout, "closed all notifications") {
		t.Errorf("unexpected close text output: %q", closeText.Stdout)
	}
}
