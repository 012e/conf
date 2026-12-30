//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"conf/internal/audit"
	"conf/internal/backends/backlight"
)

func TestTUICLIRejections(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	env := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent"),
	)

	nonTTY := runConf(t, []string{"tui"}, env...)
	if nonTTY.Code != 1 {
		t.Errorf("non-TTY tui exit code = %d, want 1\nstdout: %s\nstderr: %s", nonTTY.Code, nonTTY.Stdout, nonTTY.Stderr)
	}
	if !strings.Contains(nonTTY.Stderr, "interactive terminal") {
		t.Errorf("non-TTY tui stderr = %q, want substring %q", nonTTY.Stderr, "interactive terminal")
	}

	jsonRes := runConf(t, []string{"tui", "--json"}, env...)
	if jsonRes.Code != 2 {
		t.Errorf("tui --json exit code = %d, want 2\nstdout: %s\nstderr: %s", jsonRes.Code, jsonRes.Stdout, jsonRes.Stderr)
	}
	if !strings.Contains(jsonRes.Stderr, "--json") {
		t.Errorf("tui --json stderr = %q, want substring %q", jsonRes.Stderr, "--json")
	}

	badTab := runConf(t, []string{"tui", "--tab", "nonexistent"}, env...)
	if badTab.Code != 2 {
		t.Errorf("tui --tab nonexistent exit code = %d, want 2\nstdout: %s\nstderr: %s", badTab.Code, badTab.Stdout, badTab.Stderr)
	}
	if !strings.Contains(badTab.Stderr, "display") || !strings.Contains(badTab.Stderr, "bluetooth") || !strings.Contains(badTab.Stderr, "wifi") {
		t.Errorf("tui --tab nonexistent stderr = %q, want substrings %q, %q, and %q", badTab.Stderr, "display", "bluetooth", "wifi")
	}
}

func TestTUIShellNavigationResizeAndMouse(t *testing.T) {
	t.Parallel()
	lockShared(t, &xvfbDisplayMu)
	_, base := isolatedConfigOpts(t)
	env := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent"),
	)

	s := startTUI(t, []string{"tui"}, withTUIEnv(env...))
	s.WaitForAll(defaultTUITimeout, "Display", "Bluetooth", "Wi-Fi", "j/k move", "Brightness")

	// j/k tab switching.
	s.SendText("j")
	s.WaitForAbsent("Brightness", defaultTUITimeout)
	s.SendText("k")
	s.WaitFor("Brightness", defaultTUITimeout)

	// 1/2/3 numeric tab jumping.
	s.SendText("3")
	s.WaitForAbsent("Brightness", defaultTUITimeout)
	s.SendText("2")
	s.WaitForAbsent("Brightness", defaultTUITimeout)
	s.SendText("1")
	s.WaitFor("Brightness", defaultTUITimeout)

	// Enter focuses content, Esc returns to sidebar.
	s.PressEnter()
	s.WaitFor("esc sidebar", defaultTUITimeout)
	s.PressEsc()
	s.WaitFor("j/k move", defaultTUITimeout)

	// R triggers refresh on active tab.
	s.SendText("R")
	s.WaitForAll(defaultTUITimeout, "Display", "Brightness", "j/k move")

	// Responsive resize below narrowCutoff (64) and back.
	s.Resize(50, 24)
	s.WaitForAll(defaultTUITimeout, "Display", "Bluetooth")
	s.Resize(120, 36)
	s.WaitForAll(defaultTUITimeout, "Display", "Bluetooth", "j/k move")

	// Mouse click switches to Bluetooth tab; clicking again focuses content.
	s.ClickText("Bluetooth")
	s.WaitForAbsent("Brightness", defaultTUITimeout)
	s.ClickText("Bluetooth")
	s.WaitFor("esc sidebar", defaultTUITimeout)

	// Quit cleanly with q.
	s.SendText("q")
	s.MustExitZero(defaultTUITimeout)

	// Direct --tab launch starts focused in content; Ctrl+C exits cleanly.
	s2 := startTUI(t, []string{"tui", "--tab", "display"}, withTUISize(100, 30), withTUIEnv(env...))
	s2.WaitFor("esc sidebar", defaultTUITimeout)
	s2.PressCtrlC()
	s2.MustExitZero(defaultTUITimeout)
}

func TestTUIAuditRecordsMutation(t *testing.T) {
	t.Parallel()
	lockShared(t, &xvfbDisplayMu)
	_, base := isolatedConfigOpts(t)
	sysfsBase := t.TempDir()
	writeSysfsBacklightDevice(t, sysfsBase, "intel_backlight", "500", "1000")

	env := append(append([]envOption(nil), base...),
		withEnv("XDG_DATA_HOME", t.TempDir()),
		withEnv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent"),
		withEnv("CONF_BACKENDS_BACKLIGHT", "sysfs"),
		withEnv(backlight.EnvBacklightSysfsDir, sysfsBase),
		withEnv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight"),
	)

	s := startTUI(t, []string{"tui", "--tab", "display"}, withTUIEnv(env...))
	s.WaitFor("50%", defaultTUITimeout)
	s.SendText("l")
	s.WaitFor("brightness: 55%", defaultTUITimeout)
	s.SendText("q")
	s.MustExitZero(defaultTUITimeout)

	entries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	var found bool
	for _, entry := range entries {
		if entry.Command == "tui" && entry.Status == "ok" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected audit entry with command=%q status=%q, got %+v", "tui", "ok", entries)
	}
}
