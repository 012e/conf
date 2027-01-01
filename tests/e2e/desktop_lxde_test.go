//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const lxdeDesktopItems = "pcmanfm/LXDE/desktop-items-0.conf"

func lxdeSpec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "lxde",
			"cursor":       "lxde",
			"color-scheme": "lxde",
			"notify":       "dunstctl",
			"display":      "xrandr",
			"session":      "xscreensaver",
			"screen-off":   "xscreensaver",
			"sleep":        "",
		},
		services: []string{"org.freedesktop.Notifications", "org.lxde.SessionManager"},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				return strings.ReplaceAll(configValue(t, lxdeDesktopItems, "*", "wallpaper"), " ", "%20")
			},
			setCursor: func(t *testing.T) string {
				t.Helper()
				const file = "lxsession/LXDE/desktop.conf"
				return configValue(t, file, "GTK", "sGtk/CursorThemeName") +
					" " + configValue(t, file, "GTK", "iGtk/CursorThemeSize")
			},
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal: portalColorScheme,
			setScreenOff: func(t *testing.T) string {
				t.Helper()
				sec := "0"
				if xscreensaverValue(t, "dpmsEnabled") == "True" {
					sec = clockSeconds(t, xscreensaverValue(t, "dpmsOff"))
				}
				return sec + "/" + sec
			},
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				if xscreensaverValue(t, "mode") == "off" {
					return "off"
				}
				return clockSeconds(t, xscreensaverValue(t, "timeout"))
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return strings.TrimSpace(testkit.MustRunTool(t, "dunstctl", "is-paused"))
			},
			setDisplay: xrandrLayout,
		},
		unsupported: map[string]string{
			setSleep:     "Debian 13 has no idle tool (xidlehook, xautolock) and the image has no Xfce Power Manager",
			seeSleep:     "no idle tool to suspend with (see sleep)",
			seeScreenOff: "XScreenSaver and xset turn the screen off, not LXDE; the plan checks only notifications and wallpaper here",
			seeAutoLock:  "the timer is XScreenSaver's blank timeout, which only locks with its lock option; conf does not set it",
		},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "true",
		resumed:      "false",
		canClear:     true,
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		autoLockSec:  3000,
		moveMonitor:  moveByXrandr,
	}
}

// xscreensaverValue reads a setting that conf saved in ~/.xscreensaver.
func xscreensaverValue(t *testing.T, key string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".xscreensaver"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if name, value, ok := strings.Cut(line, ":"); ok && name == key {
			return strings.TrimSpace(value)
		}
	}
	t.Fatalf("no %s in .xscreensaver:\n%s", key, data)
	return ""
}

// clockSeconds turns XScreenSaver's "h:mm:ss" into seconds.
func clockSeconds(t *testing.T, clock string) string {
	t.Helper()
	total := 0
	for part := range strings.SplitSeq(clock, ":") {
		n, err := strconv.Atoi(part)
		if err != nil {
			t.Fatalf("XScreenSaver time %q: %v", clock, err)
		}
		total = total*60 + n
	}
	return strconv.Itoa(total)
}

func TestLXDEUsesXsetWithoutXScreenSaver(t *testing.T) {
	requireDesktop(t, "lxde")
	// Runs last, so that the settings below are restored with xset.
	t.Cleanup(func() { startXScreenSaver(t) })
	testkit.MustRunTool(t, "xscreensaver-command", "-exit")
	testkit.WaitForCondition(t, "XScreenSaver to exit", 10*time.Second, func() bool {
		return exec.CommandContext(t.Context(), "pgrep", "-x", "xscreensaver").Run() != nil
	})
	restoreIdleOnCleanup(t, setScreenOff)
	restoreAutoLockOnCleanup(t)

	lock := testkit.MustJSON[domain.SessionState](t,
		testkit.MustRunConf(t, []string{"--json", "session", "screensaver", "set", "3000"}).Stdout)
	off := testkit.MustJSON[domain.IdleTimeouts](t,
		testkit.MustRunConf(t, []string{"--json", "session", "idle", setScreenOff, "set", "7200"}).Stdout)
	if lock.Backend != "xset" || off.Backend != "xset" {
		t.Fatalf("backends = %q and %q, want xset", lock.Backend, off.Backend)
	}
	waitDesktop(t, "auto-lock", xsetAutoLock, equals("3000"))
	waitDesktop(t, "screen-off", xsetScreenOff, equals("7200/7200"))
}

// PCManFM keeps one settings file per monitor, and conf can only reach the first.
func TestLXDEWallpaperOnFirstMonitorOnly(t *testing.T) {
	spec := requireDesktop(t, "lxde")
	read := spec.reader(t, setWallpaper)
	restoreWallpaperOnCleanup(t)
	wall := writeTestPNG(t, "first monitor.png")

	res := testkit.RunConf(t, []string{"--json", "personalization", "background", "set", wall, "--output", "Virtual-2"})
	testkit.AssertCleanJSONError(t, res, 2, "first monitor")

	testkit.MustRunConf(t, []string{"personalization", "background", "set", wall})
	waitDesktop(t, "wallpaper", read, contains("first%20monitor.png"))
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	others, err := filepath.Glob(filepath.Join(config, filepath.Dir(lxdeDesktopItems), "desktop-items-[1-9]*.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range others {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), wall) {
			t.Errorf("%s has the new wallpaper, want only the first monitor to change", path)
		}
	}
}
