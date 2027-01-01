//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const (
	gnomeInterface = "org.gnome.desktop.interface"
	gnomePower     = "org.gnome.settings-daemon.plugins.power"
)

func gnomeSpec(session string) desktopSpec {
	spec := desktopSpec{
		backends: map[string]string{
			"background":   "gsettings",
			"cursor":       "gsettings",
			"color-scheme": "gsettings",
			"screen-off":   "gsettings",
			"sleep":        "gsettings",
			"notify":       "gsettings",
			"display":      "mutter",
		},
		services: []string{
			"org.gnome.Shell",
			"org.gnome.Mutter.DisplayConfig",
			"org.gnome.SessionManager",
			"org.freedesktop.Notifications",
		},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, "org.gnome.desktop.background", "picture-uri")
			},
			setCursor: func(t *testing.T) string {
				t.Helper()
				return strings.Trim(gsettingsValue(t, gnomeInterface, "cursor-theme"), "'") +
					" " + gsettingsValue(t, gnomeInterface, "cursor-size")
			},
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal: portalColorScheme,
			setScreenOff: func(t *testing.T) string {
				t.Helper()
				// One delay covers both power sources.
				sec := strings.TrimPrefix(gsettingsValue(t, "org.gnome.desktop.session", "idle-delay"), "uint32 ")
				return sec + "/" + sec
			},
			setSleep: func(t *testing.T) string {
				t.Helper()
				sec := func(source string) string {
					t.Helper()
					if gsettingsValue(t, gnomePower, "sleep-inactive-"+source+"-type") != "'suspend'" {
						return "0"
					}
					return gsettingsValue(t, gnomePower, "sleep-inactive-"+source+"-timeout")
				}
				return sec("ac") + "/" + sec("battery")
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, "org.gnome.desktop.notifications", "show-banners")
			},
			setDisplay: mutterLayout,
		},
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
		splitIdle:    map[string]bool{setSleep: true},
		moveMonitor:  moveByProfile,
	}
	spec.unsupported = map[string]string{
		seeAutoLock: "GNOME locks when the screen turns off; TestGnomeLocksWhenScreenTurnsOff covers it",
		seeSleep:    "gnome-settings-daemon ignores automatic suspend in a virtual machine",
	}
	if session == "x11" {
		spec.backends["session"] = "xset"
		spec.read[setAutoLock] = xsetAutoLock
	} else {
		spec.backends["session"] = ""
		spec.unsupported[setAutoLock] = "GNOME has no screensaver on Wayland; the screen locks when it turns off"
	}
	return spec
}

// mutterLayout reads the logical monitors from Mutter's DisplayConfig.
func mutterLayout(t *testing.T) string {
	t.Helper()
	out := testkit.MustRunTool(t, "busctl", "--user", "--json=short", "call", "org.gnome.Mutter.DisplayConfig",
		"/org/gnome/Mutter/DisplayConfig", "org.gnome.Mutter.DisplayConfig", "GetCurrentState")
	reply := testkit.MustJSON[struct {
		Data []json.RawMessage `json:"data"`
	}](t, out)
	if len(reply.Data) < 3 {
		t.Fatalf("unexpected GetCurrentState reply: %s", out)
	}
	// Each logical monitor is (x, y, scale, transform, primary, [(connector, ...)], properties).
	var screens []string
	for _, logical := range testkit.MustJSON[[][]json.RawMessage](t, string(reply.Data[2])) {
		x := testkit.MustJSON[int](t, string(logical[0]))
		y := testkit.MustJSON[int](t, string(logical[1]))
		for _, monitor := range testkit.MustJSON[[][]string](t, string(logical[5])) {
			screens = append(screens, monitor[0]+"@"+strconv.Itoa(x)+","+strconv.Itoa(y))
		}
	}
	slices.Sort(screens)
	return strings.Join(screens, " ")
}

// GNOME takes any theme with a cursors directory, so the test needs no real one.
func gnomeCursorTheme(t *testing.T) string {
	t.Helper()
	const theme = "E2E-Live-Cursor"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	iconsDir := filepath.Join(home, ".local", "share", "icons")
	createCursorTheme(t, iconsDir, theme, "E2E Live Cursor", "Live desktop test theme")
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(iconsDir, theme)) })
	return theme
}

func TestGnomeWaylandHasNoScreensaver(t *testing.T) {
	requireDesktop(t, "gnome")
	if e2eSession() != "wayland" {
		t.Skip("GNOME on X11 uses the X server's screensaver")
	}
	res := testkit.RunConf(t, []string{"--json", "session", "screensaver", "set", "50m"})
	testkit.AssertCleanJSONError(t, res, 1, "")
}

// Mutter's persistent method opens a dialog that reverts the change, so conf must not
// write the layout that survives a login.
func TestGnomeLayoutIsTemporary(t *testing.T) {
	spec := requireDesktop(t, "gnome")
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	saved := func() []byte {
		data, err := os.ReadFile(filepath.Join(config, "monitors.xml"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return data
	}
	before := saved()

	dir := t.TempDir()
	env := testkit.WithEnv("AUTORANDR_PROFILE_FOLDER", dir)
	testkit.MustRunConf(t, []string{"display", "profile", "save", "live"}, env)
	t.Cleanup(func() { _ = testkit.RunConf(t, []string{"display", "profile", "apply", "live"}, env) })
	spec.moveMonitor(t, dir, env)

	if after := saved(); !bytes.Equal(after, before) {
		t.Fatalf("applying a layout changed monitors.xml:\n%s", after)
	}
}

// GNOME has no auto-lock timeout of its own: conf's screen-off timer locks too.
func TestGnomeLocksWhenScreenTurnsOff(t *testing.T) {
	spec := requireDesktop(t, "gnome")
	wakeDesktop(t)
	t.Cleanup(func() { wakeDesktop(t) })
	restoreIdleOnCleanup(t, setScreenOff)

	sec := spec.shortest(seeScreenOff)
	testkit.MustRunConf(t, []string{"session", "idle", setScreenOff, "set", strconv.Itoa(sec)})
	// The idle time counts from the last key press.
	pressKey(t, "shift")
	testkit.WaitForCondition(t, "the screen to turn off and lock", idleWait(sec), func() bool {
		return displayPower(t) == "Off" && lockedHint(t)
	})
	unlockSession(t)
	testkit.WaitForCondition(t, "the screen to unlock", 20*time.Second, func() bool { return !lockedHint(t) })
}
