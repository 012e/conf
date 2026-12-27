//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestSessionScreensaverAndSleep(t *testing.T) {
	requireEnv(t, "DISPLAY")
	requireTool(t, "xset")
	_, env := isolatedConfigOpts(t)

	// Screensaver round-trip (always supported by Xvfb).
	origRes := mustRunConf(t, []string{"--json", "session", "screensaver", "get"}, env...)
	orig := mustJSON[domain.SessionState](t, origRes.Stdout)
	t.Cleanup(func() {
		mode := "off"
		if orig.ScreenSaver {
			mode = "on"
		}
		_ = runConf(t, []string{"session", "screensaver", mode}, env...)
	})

	if orig.Backend != "xset" {
		t.Fatalf("expected xset backend, got %q", orig.Backend)
	}

	onRes := mustRunConf(t, []string{"--json", "session", "screensaver", "on"}, env...)
	onState := mustJSON[domain.SessionState](t, onRes.Stdout)
	if !onState.ScreenSaver {
		t.Fatalf("expected screensaver enabled after 'on': %+v", onState)
	}

	togRes := mustRunConf(t, []string{"--json", "session", "screensaver", "toggle"}, env...)
	togState := mustJSON[domain.SessionState](t, togRes.Stdout)
	if togState.ScreenSaver {
		t.Fatalf("expected screensaver disabled after 'toggle': %+v", togState)
	}

	textRes := mustRunConf(t, []string{"session", "screensaver", "on"}, env...)
	if !strings.Contains(textRes.Stdout, "screensaver:") || !strings.Contains(textRes.Stdout, "on") {
		t.Errorf("unexpected text output: %q", textRes.Stdout)
	}

	offRes := mustRunConf(t, []string{"--json", "session", "screensaver", "off"}, env...)
	offState := mustJSON[domain.SessionState](t, offRes.Stdout)
	if offState.ScreenSaver {
		t.Fatalf("expected screensaver disabled after 'off': %+v", offState)
	}

	// DPMS sleep round-trip: Xvfb may or may not include the DPMS extension.
	xsetQ := mustRunTool(t, "xset", "q")
	if !strings.Contains(xsetQ, "DPMS (") || strings.Contains(xsetQ, "Server does not have the DPMS Extension") {
		t.Log("Xvfb does not support the DPMS extension; verifying session sleep get still parses cleanly")
		st := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "sleep", "get"}, env...).Stdout)
		if st.Backend != "xset" {
			t.Errorf("sleep get backend = %q, want xset", st.Backend)
		}
		return
	}

	if strings.Contains(xsetQ, "DPMS is disabled") || strings.Contains(xsetQ, "server does not have extension for +dpms") {
		t.Skip("DPMS extension disabled on X server")
	}

	sleepOn := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "sleep", "on"}, env...).Stdout)
	if !sleepOn.Enabled {
		t.Fatalf("expected sleep enabled after 'on': %+v", sleepOn)
	}
	sleepOff := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "sleep", "off"}, env...).Stdout)
	if sleepOff.Enabled {
		t.Fatalf("expected sleep disabled after 'off': %+v", sleepOff)
	}
	sleepTog := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "sleep", "toggle"}, env...).Stdout)
	if !sleepTog.Enabled {
		t.Fatalf("expected sleep enabled after 'toggle': %+v", sleepTog)
	}
}
