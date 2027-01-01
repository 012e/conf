//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const (
	mateBackground = "org.mate.background"
	mateMouse      = "org.mate.peripherals-mouse"
	matePower      = "org.mate.power-manager"
)

func mateSpec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "mate",
			"cursor":       "mate",
			"color-scheme": "mate",
			"notify":       "mate",
			"display":      "xrandr",
			"session":      "mate",
			"screen-off":   "mate",
			"sleep":        "mate",
		},
		services: []string{
			"org.mate.SettingsDaemon",
			"org.mate.PowerManager",
			"org.mate.ScreenSaver",
			// Not the notification daemon: it exits when idle, and D-Bus starts it again.
		},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				// A plain path, which the shared test expects in its URI spelling.
				return strings.ReplaceAll(gsettingsValue(t, mateBackground, "picture-filename"), " ", "%20")
			},
			setCursor: func(t *testing.T) string {
				t.Helper()
				return strings.Trim(gsettingsValue(t, mateMouse, "cursor-theme"), "'") +
					" " + gsettingsValue(t, mateMouse, "cursor-size")
			},
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal:    portalColorScheme,
			setScreenOff: gsettingsScreenOff(matePower),
			setSleep:     gsettingsSleep(matePower, "action-sleep-type-%s", "sleep-computer-%s"),
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				minutes := gsettingsValue(t, "org.mate.session", "idle-delay")
				if minutes == "0" || gsettingsValue(t, "org.mate.screensaver", "idle-activation-enabled") != "true" {
					return "off"
				}
				return minutesToSec(minutes)
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, "org.mate.NotificationDaemon", "do-not-disturb")
			},
			setDisplay: xrandrLayout,
		},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "true",
		resumed:      "false",
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		sleepSec:     10800,
		autoLockSec:  3000,
		splitIdle:    map[string]bool{setScreenOff: true, setSleep: true},
		moveMonitor:  moveByXrandr,
		// MATE stores the screensaver delay in whole minutes.
		shortestSec: map[string]int{seeAutoLock: 60},
		sessionIdle: func(t *testing.T) time.Duration {
			t.Helper()
			orig := gsettingsValue(t, "org.mate.session", "idle-delay")
			t.Cleanup(func() { testkit.MustRunTool(t, "gsettings", "set", "org.mate.session", "idle-delay", orig) })
			testkit.MustRunTool(t, "gsettings", "set", "org.mate.session", "idle-delay", "1")
			return time.Minute
		},
		// MATE Screensaver does not set LockedHint.
		locked: screenSaverActive("org.mate.ScreenSaver", "/org/mate/ScreenSaver"),
	}
}

func TestMateStoresWallpaperAsPath(t *testing.T) {
	requireDesktop(t, "mate")
	restoreWallpaperOnCleanup(t)
	wall := writeTestPNG(t, "plain path.png")
	testkit.MustRunConf(t, []string{"personalization", "background", "set", wall})
	if got := gsettingsValue(t, mateBackground, "picture-filename"); got != "'"+wall+"'" {
		t.Fatalf("picture-filename = %s, want '%s'", got, wall)
	}
}
