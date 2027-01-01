//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// desktopIdleSec reads the AC timeout of an idle timer from the desktop's own settings, bypassing conf.
func desktopIdleSec(t *testing.T, timer string) string {
	t.Helper()
	switch de := e2eDE(); de {
	case "gnome":
		if timer == "sleep" {
			return runGsettings(t, nil, "get", "org.gnome.settings-daemon.plugins.power", "sleep-inactive-ac-timeout")
		}
		return strings.TrimPrefix(runGsettings(t, nil, "get", "org.gnome.desktop.session", "idle-delay"), "uint32 ")
	case "kde":
		group, key := "Display", "TurnOffDisplayIdleTimeoutSec"
		if timer == "sleep" {
			group, key = "SuspendAndShutdown", "AutoSuspendIdleTimeoutSec"
		}
		return strings.TrimSpace(testkit.MustRunTool(t, "kreadconfig6", "--file", "powerdevilrc", "--group", "AC", "--group", group, "--key", key))
	default:
		t.Fatalf("no idle reader for desktop %q", de)
		return ""
	}
}

// TestDesktopIdleTimersApplied sets both timers with conf's auto-detected backends in the real
// user session, then asks the desktop, not conf, what they are.
func TestDesktopIdleTimersApplied(t *testing.T) {
	t.Parallel()
	requireDesktopSession(t, "", "")
	if !isVME2E() {
		t.Skip("modifies the real user session; requires desktop VM (CONF_E2E_VM=1)")
	}

	// Timeouts are far longer than the test run so the VM never blanks or suspends.
	for timer, sec := range map[string]int{"screen-off": 7200, "sleep": 10800} {
		t.Run(timer, func(t *testing.T) {
			t.Parallel()
			conf := func(args ...string) domain.IdleTimeouts {
				t.Helper()
				full := append([]string{"--json", "session", "idle", timer}, args...)
				return testkit.MustJSON[domain.IdleTimeouts](t, testkit.MustRunConf(t, full).Stdout)
			}
			orig := conf("get")
			t.Cleanup(func() {
				args := []string{"session", "idle", timer, "set", strconv.Itoa(orig.ACSec)}
				if orig.ACSec != orig.BatterySec {
					args = []string{"session", "idle", timer, "set", "--ac", strconv.Itoa(orig.ACSec), "--battery", strconv.Itoa(orig.BatterySec)}
				}
				_ = testkit.RunConf(t, args)
			})

			if st := conf("set", strconv.Itoa(sec)); st.ACSec != sec || st.BatterySec != sec {
				t.Fatalf("state after set = %+v, want %d on both", st, sec)
			}
			if got := desktopIdleSec(t, timer); got != strconv.Itoa(sec) {
				t.Fatalf("desktop %s = %q, want %d", timer, got, sec)
			}
			if st := conf("set", "never"); st.ACSec != 0 || st.BatterySec != 0 {
				t.Fatalf("state after never = %+v", st)
			}
		})
	}
}
