//go:build e2e

package e2e

import (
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

func kdeSpec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "plasma",
			"cursor":       "plasma",
			"color-scheme": "plasma",
			"notify":       "plasma",
			"display":      "kscreen",
			"session":      "kscreenlocker",
			"screen-off":   "powerdevil",
			"sleep":        "powerdevil",
		},
		services: []string{
			"org.kde.KWin",
			"org.kde.kded6",
			"org.kde.Solid.PowerManagement",
			"org.freedesktop.Notifications",
		},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				return testkit.MustRunTool(t, "busctl", "--user", "--json=short", "call",
					"org.kde.plasmashell", "/PlasmaShell", "org.kde.PlasmaShell", "wallpaper", "u", "0")
			},
			setCursor: func(t *testing.T) string {
				t.Helper()
				return readKConfig(t, "kcminputrc", "cursorTheme", "breeze_cursors", "Mouse") +
					" " + readKConfig(t, "kcminputrc", "cursorSize", "24", "Mouse")
			},
			setColorScheme: plasmaColorScheme,
			setPortal:      portalColorScheme,
			setScreenOff: func(t *testing.T) string {
				t.Helper()
				sec := func(profile string) string {
					t.Helper()
					if readKConfig(t, "powerdevilrc", "TurnOffDisplayWhenIdle", "true", profile, "Display") == "false" {
						return "0"
					}
					return readKConfig(t, "powerdevilrc", "TurnOffDisplayIdleTimeoutSec", "unset", profile, "Display")
				}
				return sec("AC") + "/" + sec("Battery")
			},
			setSleep: func(t *testing.T) string {
				t.Helper()
				sec := func(profile string) string {
					t.Helper()
					// 1 is "sleep"; PowerDevil does not suspend virtual machines by default.
					if readKConfig(t, "powerdevilrc", "AutoSuspendAction", "0", profile, "SuspendAndShutdown") != "1" {
						return "0"
					}
					return readKConfig(t, "powerdevilrc", "AutoSuspendIdleTimeoutSec", "unset", profile, "SuspendAndShutdown")
				}
				return sec("AC") + "/" + sec("Battery")
			},
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				if readKConfig(t, "kscreenlockerrc", "Autolock", "true", "Daemon") == "false" {
					return "off"
				}
				raw := readKConfig(t, "kscreenlockerrc", "Timeout", "5", "Daemon")
				minutes, err := strconv.ParseFloat(raw, 64)
				if err != nil {
					t.Fatalf("Plasma lock timeout = %q: %v", raw, err)
				}
				return strconv.Itoa(int(minutes * 60))
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				// Ask the running plasmashell, which must have noticed the change to its config file.
				return strings.TrimSpace(testkit.MustRunTool(t, "busctl", "--user", "get-property", "org.freedesktop.Notifications",
					"/org/freedesktop/Notifications", "org.freedesktop.Notifications", "Inhibited"))
			},
			setDisplay: kscreenLayout,
		},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "BreezeDark",
			domain.ColorSchemeLight: "BreezeLight",
		},
		paused:  "b true",
		resumed: "b false",
		// Plasma only accepts themes with real cursor images.
		cursorTheme:  func(*testing.T) string { return "Breeze_Light" },
		screenOffSec: 7200,
		sleepSec:     10800,
		autoLockSec:  3000,
		splitIdle:    map[string]bool{setScreenOff: true, setSleep: true},
		moveMonitor:  moveByProfile,
		unsupported: map[string]string{
			seeAutoLock: "Plasma's auto-lock takes at least 1 minute, too slow for every pull request",
		},
		// PowerDevil turns the screen off after 30s at the earliest, and warns 5s before
		// it suspends.
		shortestSec: map[string]int{seeScreenOff: 30, seeSleep: 15},
	}
}

// Plasma removes the key when the scheme is its default, Breeze Light.
func plasmaColorScheme(t *testing.T) string {
	t.Helper()
	return readKConfig(t, "kdeglobals", "ColorScheme", "BreezeLight", "General")
}

func kscreenLayout(t *testing.T) string {
	t.Helper()
	out := testkit.MustRunTool(t, "kscreen-doctor", "-j")
	// kscreen-doctor may print log lines before the JSON.
	config := testkit.MustJSON[struct {
		Outputs []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
			Pos     struct {
				X, Y int
			} `json:"pos"`
		} `json:"outputs"`
	}](t, out[max(0, strings.Index(out, "{")):])
	var screens []string
	for _, o := range config.Outputs {
		if o.Enabled {
			screens = append(screens, o.Name+"@"+strconv.Itoa(o.Pos.X)+","+strconv.Itoa(o.Pos.Y))
		}
	}
	slices.Sort(screens)
	return strings.Join(screens, " ")
}

// restorePlasmaColorScheme applies the current scheme again when the test ends.
func restorePlasmaColorScheme(t *testing.T) {
	t.Helper()
	orig := plasmaColorScheme(t)
	t.Cleanup(func() { testkit.MustRunTool(t, "plasma-apply-colorscheme", orig) })
}

func TestPlasmaColorSchemeDefaultIsError(t *testing.T) {
	requireDesktop(t, "kde")
	res := testkit.RunConf(t, []string{"--json", "personalization", "color-scheme", "set", "default"})
	testkit.AssertCleanJSONError(t, res, 1, "no preference")
}

func TestPlasmaKeepsCustomDarkScheme(t *testing.T) {
	requireDesktop(t, "kde")
	const name = "ConfE2EDark"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local", "share", "color-schemes")
	dark, err := os.ReadFile("/usr/share/color-schemes/BreezeDark.colors")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".colors")
	custom := strings.Replace(string(dark), "ColorScheme=BreezeDark", "ColorScheme="+name, 1)
	if err := os.WriteFile(path, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	restorePlasmaColorScheme(t)

	testkit.MustRunTool(t, "plasma-apply-colorscheme", name)
	waitDesktop(t, "color scheme", plasmaColorScheme, equals(name))
	testkit.MustRunConf(t, []string{"personalization", "color-scheme", "set", "dark"})
	if got := plasmaColorScheme(t); got != name {
		t.Fatalf("color scheme after 'set dark' = %q, want the custom dark scheme %q to stay", got, name)
	}
}

func TestPlasmaWarnsAboutAutomaticDayNight(t *testing.T) {
	requireDesktop(t, "kde")
	key := []string{"--file", "kdeglobals", "--group", "KDE", "--key", "AutomaticLookAndFeel"}
	if got := readKConfig(t, "kdeglobals", "AutomaticLookAndFeel", "unset", "KDE"); got != "unset" {
		t.Fatalf("AutomaticLookAndFeel = %q before the test, want it unset", got)
	}
	restorePlasmaColorScheme(t)
	testkit.MustRunTool(t, "kwriteconfig6", append(key, "--type", "bool", "true")...)
	t.Cleanup(func() { testkit.MustRunTool(t, "kwriteconfig6", append(key, "--delete")...) })

	st := testkit.MustJSON[domain.ColorSchemeState](t,
		testkit.MustRunConf(t, []string{"--json", "personalization", "color-scheme", "set", "dark"}).Stdout)
	if !slices.ContainsFunc(st.Warnings, contains("automatic day/night")) {
		t.Fatalf("warnings = %q, want one about automatic day/night switching", st.Warnings)
	}
}

// Plasma has no "forever", so a pause lasts a year.
func TestPlasmaPauseEndsInAYear(t *testing.T) {
	requireDesktop(t, "kde")
	t.Cleanup(func() { testkit.MustRunConf(t, []string{"notify", "resume"}) })
	testkit.MustRunConf(t, []string{"notify", "pause"})

	raw := readKConfig(t, "plasmanotifyrc", "Until", "", "DoNotDisturb")
	until, err := time.ParseInLocation("2006,1,2,15,4,5", raw, time.Local)
	if err != nil {
		t.Fatalf("DoNotDisturb Until = %q: %v", raw, err)
	}
	now := time.Now()
	if until.Before(now.AddDate(0, 0, 364)) || until.After(now.AddDate(0, 0, 367)) {
		t.Fatalf("DoNotDisturb Until = %v, want about a year from now", until)
	}
}
