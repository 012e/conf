//go:build e2e

package e2e

import (
	"strconv"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestDesktopIdleTimers(t *testing.T) {
	spec := requireLiveDesktop(t)
	for timer, sec := range map[string]int{setScreenOff: spec.screenOffSec, setSleep: spec.sleepSec} {
		t.Run(timer, func(t *testing.T) {
			read := spec.reader(t, timer)
			idle := []string{"session", "idle", timer, "set"}
			set := func(args ...string) {
				t.Helper()
				testkit.MustRunConf(t, append(idle, args...))
			}
			restoreIdleOnCleanup(t, timer)

			ac, battery := strconv.Itoa(sec), strconv.Itoa(sec-600)
			set(ac)
			waitDesktop(t, timer, read, equals(ac+"/"+ac))

			split := []string{"--ac", ac, "--battery", battery}
			if spec.splitIdle[timer] {
				set(split...)
				waitDesktop(t, timer, read, equals(ac+"/"+battery))
			} else if res := testkit.RunConf(t, append(idle, split...)); res.Code != 2 {
				t.Errorf("different AC and battery values exited %d, want 2 (stderr: %s)", res.Code, res.Stderr)
			}

			set("never")
			waitDesktop(t, timer, read, equals("0/0"))
		})
	}
}

func TestDesktopAutoLock(t *testing.T) {
	spec := requireLiveDesktop(t)
	if spec.refuses(t, "session", "session", "screensaver", "set", "50m") {
		return
	}
	read := spec.reader(t, setAutoLock)
	screensaver := func(args ...string) {
		t.Helper()
		testkit.MustRunConf(t, append([]string{"session", "screensaver"}, args...))
	}
	restoreAutoLockOnCleanup(t)

	sec := strconv.Itoa(spec.autoLockSec)
	screensaver("set", sec)
	waitDesktop(t, "auto-lock", read, equals(sec))
	screensaver("off")
	waitDesktop(t, "auto-lock", read, equals("off"))
	// "on" may bring back another timeout, as `xset s on` does.
	screensaver("on")
	waitDesktop(t, "auto-lock", read, func(got string) bool { return got != "off" })
}

func restoreIdleOnCleanup(t *testing.T, timer string) {
	t.Helper()
	orig := testkit.MustJSON[domain.IdleTimeouts](t,
		testkit.MustRunConf(t, []string{"--json", "session", "idle", timer, "get"}).Stdout)
	t.Cleanup(func() {
		args := []string{"session", "idle", timer, "set"}
		if orig.ACSec == orig.BatterySec {
			args = append(args, strconv.Itoa(orig.ACSec))
		} else {
			args = append(args, "--ac", strconv.Itoa(orig.ACSec), "--battery", strconv.Itoa(orig.BatterySec))
		}
		_ = testkit.RunConf(t, args)
	})
}

func restoreAutoLockOnCleanup(t *testing.T) {
	t.Helper()
	orig := testkit.MustJSON[domain.SessionState](t,
		testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "get"}).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"session", "screensaver", "set", strconv.Itoa(orig.ScreenSaverSec)})
		mode := "off"
		if orig.ScreenSaver {
			mode = "on"
		}
		_ = testkit.RunConf(t, []string{"session", "screensaver", mode})
	})
}
