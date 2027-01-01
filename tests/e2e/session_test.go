//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestSessionScreensaverAndSleep(t *testing.T) {
	t.Parallel() // sole xset screensaver/DPMS mutator
	skipInVM(t)
	requireX11Session(t)
	requireTool(t, "xset")
	_, env := testkit.IsolatedConfigOpts(t)

	// Screensaver round-trip (always supported by Xvfb).
	origRes := testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "get"}, env...)
	orig := testkit.MustJSON[domain.SessionState](t, origRes.Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"session", "screensaver", "set", strconv.Itoa(orig.ScreenSaverSec)}, env...)
		mode := "off"
		if orig.ScreenSaver {
			mode = "on"
		}
		_ = testkit.RunConf(t, []string{"session", "screensaver", mode}, env...)
	})

	if orig.Backend != "xset" {
		t.Fatalf("expected xset backend, got %q", orig.Backend)
	}

	onRes := testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "on"}, env...)
	onState := testkit.MustJSON[domain.SessionState](t, onRes.Stdout)
	if !onState.ScreenSaver {
		t.Fatalf("expected screensaver enabled after 'on': %+v", onState)
	}

	togRes := testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "toggle"}, env...)
	togState := testkit.MustJSON[domain.SessionState](t, togRes.Stdout)
	if togState.ScreenSaver {
		t.Fatalf("expected screensaver disabled after 'toggle': %+v", togState)
	}

	textRes := testkit.MustRunConf(t, []string{"session", "screensaver", "on"}, env...)
	if !strings.Contains(textRes.Stdout, "screensaver:") || !strings.Contains(textRes.Stdout, "on") {
		t.Errorf("unexpected text output: %q", textRes.Stdout)
	}

	offRes := testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "off"}, env...)
	offState := testkit.MustJSON[domain.SessionState](t, offRes.Stdout)
	if offState.ScreenSaver {
		t.Fatalf("expected screensaver disabled after 'off': %+v", offState)
	}

	ssSet5m := testkit.MustJSON[domain.SessionState](t, testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "set", "5m"}, env...).Stdout)
	if !ssSet5m.ScreenSaver || ssSet5m.ScreenSaverSec != 300 {
		t.Fatalf("expected screensaver enabled (300s) after 'set 5m': %+v", ssSet5m)
	}

	ssSet0 := testkit.MustJSON[domain.SessionState](t, testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "set", "0"}, env...).Stdout)
	if ssSet0.ScreenSaver || ssSet0.ScreenSaverSec != 0 {
		t.Fatalf("expected screensaver disabled (0s) after 'set 0': %+v", ssSet0)
	}
}

func TestXsetScreenOff(t *testing.T) {
	t.Parallel() // sole xset DPMS mutator
	// Xvfb has no DPMS, so only the system VM can change the timeout.
	skipInVMExceptSystem(t)
	requireX11Session(t)
	requireTool(t, "xset")
	_, env := testkit.IsolatedConfigOpts(t)
	screenOff := func(args ...string) domain.IdleTimeouts {
		t.Helper()
		full := append([]string{"--json", "session", "idle", "screen-off", "--backend", "xset"}, args...)
		return testkit.MustJSON[domain.IdleTimeouts](t, testkit.MustRunConf(t, full, env...).Stdout)
	}

	orig := screenOff("get")
	if orig.Backend != "xset" {
		t.Fatalf("expected xset backend, got %q", orig.Backend)
	}

	// Xvfb may or may not include the DPMS extension.
	xsetQ := testkit.MustRunTool(t, "xset", "q")
	if !strings.Contains(xsetQ, "DPMS (") || strings.Contains(xsetQ, "Server does not have the DPMS Extension") {
		// xset itself exits 0 here.
		res := testkit.RunConf(t, []string{"--json", "session", "idle", "screen-off", "--backend", "xset", "set", "10m"}, env...)
		testkit.AssertCleanJSONError(t, res, 1, "xset")
		return
	}

	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"session", "idle", "screen-off", "--backend", "xset", "set", strconv.Itoa(orig.ACSec)}, env...)
	})
	if st := screenOff("set", "10m"); st.ACSec != 600 || st.BatterySec != 600 {
		t.Fatalf("expected 600s after 'set 10m': %+v", st)
	}
	if st := screenOff("set", "never"); st.ACSec != 0 || st.BatterySec != 0 {
		t.Fatalf("expected never after 'set never': %+v", st)
	}
}
