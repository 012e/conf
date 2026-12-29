//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestSessionScreensaverAndSleep(t *testing.T) {
	t.Parallel() // sole xset screensaver/DPMS mutator
	requireEnv(t, "DISPLAY")
	requireTool(t, "xset")
	_, env := isolatedConfigOpts(t)

	// Screensaver round-trip (always supported by Xvfb).
	origRes := mustRunConf(t, []string{"--json", "session", "screensaver", "get"}, env...)
	orig := mustJSON[domain.SessionState](t, origRes.Stdout)
	t.Cleanup(func() {
		_ = runConf(t, []string{"session", "screensaver", "set", strconv.Itoa(orig.ScreenSaverSec)}, env...)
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

	ssSet5m := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "screensaver", "set", "5m"}, env...).Stdout)
	if !ssSet5m.ScreenSaver || ssSet5m.ScreenSaverSec != 300 {
		t.Fatalf("expected screensaver enabled (300s) after 'set 5m': %+v", ssSet5m)
	}

	ssSet0 := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "screensaver", "set", "0"}, env...).Stdout)
	if ssSet0.ScreenSaver || ssSet0.ScreenSaverSec != 0 {
		t.Fatalf("expected screensaver disabled (0s) after 'set 0': %+v", ssSet0)
	}

	idleText := mustRunConf(t, []string{"session", "idle", "get"}, env...)
	if !strings.Contains(idleText.Stdout, "screen-sleep:") || !strings.Contains(idleText.Stdout, "screensaver:") {
		t.Errorf("unexpected session idle get text output: %q", idleText.Stdout)
	}

	// DPMS idle round-trip: Xvfb may or may not include the DPMS extension.
	xsetQ := mustRunTool(t, "xset", "q")
	if !strings.Contains(xsetQ, "DPMS (") || strings.Contains(xsetQ, "Server does not have the DPMS Extension") {
		t.Log("Xvfb does not support the DPMS extension; verifying session idle get still parses cleanly")
		st := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "get"}, env...).Stdout)
		if st.Backend != "xset" {
			t.Errorf("idle get backend = %q, want xset", st.Backend)
		}
		return
	}

	if strings.Contains(xsetQ, "DPMS is disabled") || strings.Contains(xsetQ, "server does not have extension for +dpms") {
		t.Skip("DPMS extension disabled on X server")
	}

	t.Cleanup(func() {
		_ = runConf(t, []string{
			"session", "idle", "set",
			"--standby", strconv.Itoa(orig.StandbySec),
			"--suspend", strconv.Itoa(orig.SuspendSec),
			"--off", strconv.Itoa(orig.OffSec),
		}, env...)
		mode := "off"
		if orig.Enabled {
			mode = "on"
		}
		_ = runConf(t, []string{"session", "idle", mode}, env...)
	})

	idleOn := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "on"}, env...).Stdout)
	if !idleOn.Enabled {
		t.Fatalf("expected idle enabled after 'on': %+v", idleOn)
	}
	idleOff := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "off"}, env...).Stdout)
	if idleOff.Enabled {
		t.Fatalf("expected idle disabled after 'off': %+v", idleOff)
	}
	idleTog := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "toggle"}, env...).Stdout)
	if !idleTog.Enabled {
		t.Fatalf("expected idle enabled after 'toggle': %+v", idleTog)
	}

	idleSet10m := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "set", "10m"}, env...).Stdout)
	if !idleSet10m.Enabled || idleSet10m.StandbySec != 0 || idleSet10m.SuspendSec != 0 || idleSet10m.OffSec != 600 {
		t.Fatalf("expected idle on (off 600s, standby/suspend 0) after 'set 10m': %+v", idleSet10m)
	}

	idleSetStaged := mustJSON[domain.SessionState](t, mustRunConf(t, []string{"--json", "session", "idle", "set", "--standby", "5m", "--suspend", "10m", "--off", "15m"}, env...).Stdout)
	if !idleSetStaged.Enabled || idleSetStaged.StandbySec != 300 || idleSetStaged.SuspendSec != 600 || idleSetStaged.OffSec != 900 {
		t.Fatalf("expected idle on (300/600/900) after staged 'set': %+v", idleSetStaged)
	}
}
