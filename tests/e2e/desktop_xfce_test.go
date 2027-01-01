//go:build e2e

package e2e

import (
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func xfceSpec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "xfce",
			"cursor":       "xfce",
			"color-scheme": "xfce",
			"notify":       "xfce",
			"display":      "xrandr",
			"session":      "xfce",
			"screen-off":   "xfce",
			"sleep":        "xfce",
		},
		services: []string{
			"org.xfce.SessionManager",
			"org.xfce.PowerManager",
			"org.xfce.ScreenSaver",
			"org.freedesktop.Notifications",
		},
		read: map[string]reader{
			setWallpaper: xfceWallpaper,
			setCursor: func(t *testing.T) string {
				t.Helper()
				return xfconfValue(t, "xsettings", "/Gtk/CursorThemeName", "") +
					" " + xfconfValue(t, "xsettings", "/Gtk/CursorThemeSize", "")
			},
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal: portalColorScheme,
			setScreenOff: func(t *testing.T) string {
				t.Helper()
				sec := func(source string) string {
					t.Helper()
					if xfcePowerValue(t, "dpms-enabled", "true") == "false" {
						return "0"
					}
					// DPMS has two stages that both darken the screen. conf uses only "off".
					if sleep := xfcePowerValue(t, "dpms-on-"+source+"-sleep", "unset"); sleep != "0" {
						return "sleep stage " + sleep
					}
					return minutesToSec(xfcePowerValue(t, "dpms-on-"+source+"-off", "unset"))
				}
				return sec("ac") + "/" + sec("battery")
			},
			setSleep: func(t *testing.T) string {
				t.Helper()
				sec := func(source string) string {
					t.Helper()
					return minutesToSec(xfcePowerValue(t, "inactivity-on-"+source, "0"))
				}
				return sec("ac") + "/" + sec("battery")
			},
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				value := func(property, def string) string {
					t.Helper()
					return xfconfValue(t, "xfce4-screensaver", property, def)
				}
				if value("/saver/enabled", "true") == "false" || value("/saver/idle-activation/enabled", "true") == "false" {
					return "off"
				}
				return minutesToSec(value("/saver/idle-activation/delay", "5"))
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return xfconfValue(t, "xfce4-notifyd", "/do-not-disturb", "false")
			},
			setDisplay: xrandrLayout,
		},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "true",
		resumed:      "false",
		canClear:     true, // the VM image turns the notification log on
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		sleepSec:     10800,
		autoLockSec:  3000,
		splitIdle:    map[string]bool{setScreenOff: true, setSleep: true},
		moveMonitor:  moveByXrandr,
		// Xfce stores these timeouts in whole minutes.
		shortestSec: map[string]int{seeScreenOff: 60, seeAutoLock: 60, seeSleep: 60},
		// Xfce Screensaver does not set LockedHint.
		locked: screenSaverActive("org.xfce.ScreenSaver", "/org/xfce/ScreenSaver"),
	}
}

// xfconfValue returns def when the property is not set.
func xfconfValue(t *testing.T, channel, property, def string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "xfconf-query", "-c", channel, "-p", property).Output()
	if err != nil {
		return def
	}
	return strings.TrimSpace(string(out))
}

func xfcePowerValue(t *testing.T, name, def string) string {
	t.Helper()
	return xfconfValue(t, "xfce4-power-manager", "/xfce4-power-manager/"+name, def)
}

// minutesToSec returns anything that is not a number as it is, so that a failure shows it.
func minutesToSec(minutes string) string {
	n, err := strconv.Atoi(minutes)
	if err != nil {
		return minutes
	}
	return strconv.Itoa(n * 60)
}

// xfceWallpaper requires both monitors of the VM to show the same image.
func xfceWallpaper(t *testing.T) string {
	t.Helper()
	image := func(monitor string) string {
		t.Helper()
		return xfconfValue(t, "xfce4-desktop", "/backdrop/screen0/monitor"+monitor+"/workspace0/last-image", "unset")
	}
	first, second := image("Virtual-1"), image("Virtual-2")
	if first != second {
		return "the monitors differ"
	}
	return strings.ReplaceAll(first, " ", "%20")
}

// screenSaverActive asks a screensaver whether it covers the screen.
func screenSaverActive(name, path string) func(t *testing.T) bool {
	return func(t *testing.T) bool {
		t.Helper()
		out := testkit.MustRunTool(t, "busctl", "--user", "call", name, path, name, "GetActive")
		return strings.TrimSpace(out) == "b true"
	}
}

// The image has more than one notification daemon, and each desktop must run its own.
func TestGtkNotificationServer(t *testing.T) {
	want, ok := map[string]string{
		"xfce":     "Xfce Notify Daemon",
		"cinnamon": "cinnamon",
		"mate":     "Notification Daemon",
	}[e2eDE()]
	if !ok {
		t.Skip("only for the desktops of the gtk image")
	}
	requireLiveDesktop(t)
	if got := notificationServer(t); !strings.HasPrefix(got, `ssss "`+want+`"`) {
		t.Fatalf("notification server = %s, want %s", got, want)
	}
}

func TestXfceWarnsAboutGTKTheme(t *testing.T) {
	requireDesktop(t, "xfce")
	set := func(args ...string) {
		t.Helper()
		testkit.MustRunTool(t, "xfconf-query", append([]string{"-c", "xsettings", "-p", "/Net/ThemeName"}, args...)...)
	}
	theme := xfconfValue(t, "xsettings", "/Net/ThemeName", "")
	t.Cleanup(func() {
		if theme == "" {
			set("-r")
		} else {
			set("-s", theme)
		}
	})
	orig := testkit.MustJSON[domain.ColorSchemeState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "color-scheme", "get"}).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"personalization", "color-scheme", "set", string(orig.Scheme)})
	})
	set("-n", "-t", "string", "-s", "Adwaita")

	warns := func(scheme string) bool {
		t.Helper()
		st := testkit.MustJSON[domain.ColorSchemeState](t,
			testkit.MustRunConf(t, []string{"--json", "personalization", "color-scheme", "set", scheme}).Stdout)
		return slices.ContainsFunc(st.Warnings, contains("GTK 3 apps follow the theme"))
	}
	if !warns("dark") {
		t.Error("no warning about a light GTK theme with the dark color scheme")
	}
	if warns("light") {
		t.Error("warning about a light GTK theme with the light color scheme")
	}
}

func TestXfceClearEmptiesLog(t *testing.T) {
	spec := requireDesktop(t, "xfce")
	paused := spec.reader(t, setNotifications)
	restorePauseOnCleanup(t)
	setLog := func(on bool) {
		t.Helper()
		testkit.MustRunTool(t, "xfconf-query", "-c", "xfce4-notifyd", "-p", "/notification-log",
			"-n", "-t", "bool", "-s", strconv.FormatBool(on))
	}
	t.Cleanup(func() { setLog(true) })
	setLog(true)
	entries := func() int {
		t.Helper()
		out := testkit.MustRunTool(t, "busctl", "--user", "--json=short", "call", "org.xfce.Notifyd",
			"/org/xfce/Notifyd", "org.xfce.Notifyd.Log", "List", "sub", "", "1000", "false")
		reply := testkit.MustJSON[struct {
			Data [][]any `json:"data"`
		}](t, out)
		if len(reply.Data) != 1 {
			t.Fatalf("unexpected List reply: %s", out)
		}
		return len(reply.Data[0])
	}

	// By default only notifications that were not shown are logged.
	testkit.MustRunConf(t, []string{"notify", "pause"})
	waitDesktop(t, "do not disturb", paused, equals(spec.paused))
	testkit.MustRunTool(t, "notify-send", "CONFTEST", "conf e2e")
	testkit.WaitForCondition(t, "a log entry", 10*time.Second, func() bool { return entries() > 0 })
	testkit.MustRunConf(t, []string{"notify", "clear"})
	testkit.WaitForCondition(t, "an empty log", 10*time.Second, func() bool { return entries() == 0 })

	setLog(false)
	res := testkit.RunConf(t, []string{"--json", "notify", "clear"})
	testkit.AssertCleanJSONError(t, res, 1, "notification log is turned off")
}
