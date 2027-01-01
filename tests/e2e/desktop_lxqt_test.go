//go:build e2e

package e2e

import (
	"context"
	"encoding/binary"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func lxqtSpec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "lxqt",
			"cursor":       "lxqt",
			"color-scheme": "",
			"notify":       "lxqt",
			"display":      "xrandr",
			"session":      "lxqt",
			"screen-off":   "lxqt",
			"sleep":        "lxqt",
		},
		services: []string{
			"org.freedesktop.Notifications",
			"org.lxqt.lxqt-powermanagement",
			"org.pcmanfm.PCManFM",
		},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				path := configValue(t, "pcmanfm-qt/lxqt/settings.conf", "Desktop", "Wallpaper")
				return strings.ReplaceAll(path, " ", "%20")
			},
			// LXQt applies it at the next login, so the stored setting is all there is to read.
			setCursor: func(t *testing.T) string {
				t.Helper()
				return configValue(t, "lxqt/session.conf", "Mouse", "cursor_theme") +
					" " + configValue(t, "lxqt/session.conf", "Mouse", "cursor_size")
			},
			setScreenOff: func(t *testing.T) string {
				t.Helper()
				// LXQt::Power::PowerMonitorOff. Debian 13 has 2.1, which has no separate monitor time.
				return lxqtIdleSec(t, "AC", "5") + "/" + lxqtIdleSec(t, "Battery", "5")
			},
			setSleep: func(t *testing.T) string {
				t.Helper()
				// LXQt::Power::PowerSuspend.
				return lxqtIdleSec(t, "AC", "4") + "/" + lxqtIdleSec(t, "Battery", "4")
			},
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				// -2 is "lock screen".
				ac, battery := lxqtIdleSec(t, "AC", "-2"), lxqtIdleSec(t, "Battery", "-2")
				switch {
				case ac != battery:
					return ac + "/" + battery
				case ac == "0":
					return "off"
				}
				return ac
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return configValue(t, "lxqt/notifications.conf", "General", "doNotDisturb")
			},
			setDisplay: xrandrLayout,
		},
		unsupported: map[string]string{
			setColorScheme: "LXQt has no dark/light setting",
			setPortal:      "LXQt's portal does not report a color scheme",
		},
		paused:      "true",
		resumed:     "false",
		cursorTheme: gnomeCursorTheme,
		// The settings hold at most 59:59.
		screenOffSec: 3300,
		sleepSec:     3300,
		autoLockSec:  3300,
		splitIdle:    map[string]bool{setScreenOff: true, setSleep: true},
		moveMonitor:  moveByXrandr,
		shortestSec:  map[string]int{seeScreenOff: 61, seeAutoLock: 60, seeSleep: 60},
		// LXQt locks with `xdg-screensaver lock`, which asks XScreenSaver.
		locked: xscreensaverLocked,
		unlock: func(t *testing.T) {
			t.Helper()
			// XScreenSaver answers `loginctl unlock-session` with its password dialog only.
			testkit.MustRunTool(t, "pkill", "-KILL", "xscreensaver")
			startXScreenSaver(t)
		},
	}
}

func xscreensaverLocked(t *testing.T) bool {
	t.Helper()
	// The command fails while XScreenSaver is not running, and then nothing is locked.
	out, _ := exec.CommandContext(t.Context(), "xscreensaver-command", "-time").Output()
	return strings.Contains(string(out), "screen locked since")
}

// startXScreenSaver starts a daemon that outlives the test.
func startXScreenSaver(t *testing.T) {
	t.Helper()
	// Not t.Context, which is already canceled when cleanups run.
	ctx := context.WithoutCancel(t.Context())
	if err := exec.CommandContext(ctx, "sh", "-c", "setsid xscreensaver -no-splash </dev/null >/dev/null 2>&1 &").Run(); err != nil {
		t.Fatalf("start xscreensaver: %v", err)
	}
	testkit.WaitForCondition(t, "XScreenSaver to start", 10*time.Second, func() bool {
		return exec.CommandContext(ctx, "xscreensaver-command", "-version").Run() == nil
	})
}

// A character of a QSettings value: a hex escape, another escape, or itself.
var reQtChar = regexp.MustCompile(`\\x[0-9a-fA-F]+|\\.|[^"]`)

// lxqtIdleSec returns the idle time on source if it leads to action, else "0". QSettings
// stores the time as "@Variant(...)" around the bytes of a QTime, which end in the
// milliseconds since midnight.
func lxqtIdleSec(t *testing.T, source, action string) string {
	t.Helper()
	const file = "lxqt/lxqt-powermanagement.conf"
	if configValue(t, file, "General", "idleness"+source+"Action") != action {
		return "0"
	}
	raw := configValue(t, file, "General", "idleness"+source+"Time")
	body, ok := strings.CutPrefix(strings.Trim(raw, `"`), "@Variant(")
	if !ok {
		return "900" // the daemon's default
	}
	var data []byte
	for _, c := range reQtChar.FindAllString(strings.TrimSuffix(body, ")"), -1) {
		switch {
		case strings.HasPrefix(c, `\x`):
			n, err := strconv.ParseUint(c[2:], 16, 8)
			if err != nil {
				t.Fatalf("idle time %q: %v", raw, err)
			}
			data = append(data, byte(n))
		case len(c) == 2 && c[0] == '\\':
			data = append(data, strings.NewReplacer(`\0`, "\x00", `\a`, "\a", `\b`, "\b", `\f`, "\f",
				`\n`, "\n", `\r`, "\r", `\t`, "\t", `\v`, "\v", `\\`, `\`, `\"`, `"`).Replace(c)...)
		default:
			data = append(data, c...)
		}
	}
	if len(data) != 8 {
		t.Fatalf("idle time %q holds %d bytes, want 8", raw, len(data))
	}
	return strconv.Itoa(int(binary.BigEndian.Uint32(data[4:]) / 1000))
}

func TestLXQtOneIdleActionPerSource(t *testing.T) {
	spec := requireDesktop(t, "lxqt")
	sleep, lock := spec.reader(t, setSleep), spec.reader(t, setAutoLock)
	restoreIdleOnCleanup(t, setSleep)
	restoreAutoLockOnCleanup(t)
	sec := strconv.Itoa(spec.autoLockSec)
	setSleepTo := []string{"--json", "session", "idle", setSleep, "set"}
	screensaver := []string{"--json", "session", "screensaver"}

	testkit.MustRunConf(t, append(screensaver, "set", sec))
	testkit.AssertCleanJSONError(t, testkit.RunConf(t, append(setSleepTo, sec)), 1, "it locks the screen")
	if got := sleep(t) + " " + lock(t); got != "0/0 "+sec {
		t.Fatalf("sleep and auto-lock = %q after refusing sleep", got)
	}

	// Before 2.4, screen-off needs the same action.
	screenOff := []string{"--json", "session", "idle", setScreenOff, "set", sec}
	testkit.AssertCleanJSONError(t, testkit.RunConf(t, screenOff), 1, "already in use")
	if got := lock(t); got != sec {
		t.Fatalf("auto-lock = %q after refusing screen-off", got)
	}

	testkit.MustRunConf(t, append(screensaver, "off"))
	testkit.MustRunConf(t, append(setSleepTo, sec))
	testkit.AssertCleanJSONError(t, testkit.RunConf(t, append(screensaver, "set", sec)), 1, "set to sleep")
	if got := sleep(t) + " " + lock(t); got != sec+"/"+sec+" off" {
		t.Fatalf("sleep and auto-lock = %q after refusing auto-lock", got)
	}
}

// lxqt-notificationd only watches a settings file that existed when it started. The VM
// image has one, so this test gives conf an empty config directory, as on a new account.
func TestLXQtFirstPauseNeedsNewLogin(t *testing.T) {
	requireDesktop(t, "lxqt")
	env := testkit.WithEnv("XDG_CONFIG_HOME", t.TempDir())
	res := testkit.RunConf(t, []string{"--json", "notify", "pause"}, env)
	testkit.AssertCleanJSONError(t, res, 1, "log out and back in")

	got := testkit.MustJSON[domain.NotifyStatus](t, testkit.MustRunConf(t, []string{"--json", "notify", "get"}, env).Stdout)
	if !got.Paused {
		t.Fatal("the setting was not saved")
	}
	testkit.MustRunConf(t, []string{"notify", "resume"}, env)
}
