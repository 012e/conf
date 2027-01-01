//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const (
	cinnamonInterface = "org.cinnamon.desktop.interface"
	cinnamonPower     = "org.cinnamon.settings-daemon.plugins.power"
	cinnamonSession   = "org.cinnamon.desktop.session"
	xappPortal        = "org.x.apps.portal"
)

func cinnamonSpec(string) desktopSpec {
	const vm = "cinnamon-settings-daemon does no power saving in a virtual machine"
	return desktopSpec{
		backends: map[string]string{
			"background":   "cinnamon",
			"cursor":       "cinnamon",
			"color-scheme": "xapp",
			"notify":       "cinnamon",
			"display":      "xrandr",
			"session":      "cinnamon",
			"screen-off":   "cinnamon",
			"sleep":        "cinnamon",
		},
		services: []string{
			"org.Cinnamon",
			"org.cinnamon.SettingsDaemon.Power",
			"org.cinnamon.ScreenSaver",
			"org.freedesktop.Notifications",
		},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, "org.cinnamon.desktop.background", "picture-uri")
			},
			setCursor: func(t *testing.T) string {
				t.Helper()
				return strings.Trim(gsettingsValue(t, cinnamonInterface, "cursor-theme"), "'") +
					" " + gsettingsValue(t, cinnamonInterface, "cursor-size")
			},
			setColorScheme: xappColorScheme,
			setPortal:      portalColorScheme,
			setScreenOff:   gsettingsScreenOff(cinnamonPower),
			setSleep:       gsettingsSleep(cinnamonPower, "sleep-inactive-%s-type", "sleep-inactive-%s-timeout"),
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				// The delay is the only switch: Cinnamon ignores its on/off key.
				if delay := cinnamonIdleDelay(t); delay != "0" {
					return delay
				}
				return "off"
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, "org.cinnamon.desktop.notifications", "display-notifications")
			},
			setDisplay: xrandrLayout,
		},
		unsupported: map[string]string{seeScreenOff: vm, seeSleep: vm},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "false",
		resumed:      "true",
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		sleepSec:     10800,
		autoLockSec:  3000,
		splitIdle:    map[string]bool{setScreenOff: true, setSleep: true},
		moveMonitor:  moveByXrandr,
		// Cinnamon Screensaver does not set LockedHint.
		locked: screenSaverActive("org.cinnamon.ScreenSaver", "/org/cinnamon/ScreenSaver"),
	}
}

func cinnamonIdleDelay(t *testing.T) string {
	t.Helper()
	return strings.TrimPrefix(gsettingsValue(t, cinnamonSession, "idle-delay"), "uint32 ")
}

// xappColorScheme reads the key of Cinnamon and MATE.
func xappColorScheme(t *testing.T) string {
	t.Helper()
	return gsettingsValue(t, xappPortal, "color-scheme")
}

// gsettingsScreenOff reads the sleep-display-{ac,battery} keys of Cinnamon and MATE.
func gsettingsScreenOff(schema string) reader {
	return func(t *testing.T) string {
		t.Helper()
		return gsettingsValue(t, schema, "sleep-display-ac") + "/" + gsettingsValue(t, schema, "sleep-display-battery")
	}
}

// gsettingsSleep reads an action and a timeout per power source; %s in a key is the source.
func gsettingsSleep(schema, actionKey, timeoutKey string) reader {
	return func(t *testing.T) string {
		t.Helper()
		sec := func(source string) string {
			t.Helper()
			if gsettingsValue(t, schema, strings.Replace(actionKey, "%s", source, 1)) != "'suspend'" {
				return "0"
			}
			return gsettingsValue(t, schema, strings.Replace(timeoutKey, "%s", source, 1))
		}
		return sec("ac") + "/" + sec("battery")
	}
}

func TestCinnamonAutoLockOffForgetsDelay(t *testing.T) {
	spec := requireDesktop(t, "cinnamon")
	restoreAutoLockOnCleanup(t)
	screensaver := func(args ...string) {
		t.Helper()
		testkit.MustRunConf(t, append([]string{"session", "screensaver"}, args...))
	}

	screensaver("set", strconv.Itoa(spec.autoLockSec))
	screensaver("off")
	if got := cinnamonIdleDelay(t); got != "0" {
		t.Fatalf("idle-delay after off = %s, want 0", got)
	}
	screensaver("on")
	if got := cinnamonIdleDelay(t); got != "900" {
		t.Fatalf("idle-delay after on = %s, want 900", got)
	}
}
