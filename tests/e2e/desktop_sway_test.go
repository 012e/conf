//go:build e2e

package e2e

import (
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

func swaySpec(string) desktopSpec {
	timer := func(name string) reader {
		return func(t *testing.T) string {
			t.Helper()
			sec := strconv.Itoa(idleServiceSec(t, name))
			return sec + "/" + sec
		}
	}
	return desktopSpec{
		backends: map[string]string{
			"background":   "swww",
			"cursor":       "xcursor",
			"color-scheme": "gsettings",
			"notify":       "swaync",
			"display":      "wlr-randr",
			"session":      "swayidle",
			"screen-off":   "swayidle",
			"sleep":        "swayidle",
		},
		services: []string{"org.freedesktop.Notifications", "org.erikreider.swaync.cc"},
		read: map[string]reader{
			setWallpaper: func(t *testing.T) string {
				t.Helper()
				return strings.ReplaceAll(testkit.MustRunTool(t, "swww", "query"), " ", "%20")
			},
			setCursor: swayCursor,
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal:    portalColorScheme,
			setScreenOff: timer("screen-off"),
			setSleep:     timer("sleep"),
			setAutoLock: func(t *testing.T) string {
				t.Helper()
				if sec := idleServiceSec(t, "lock"); sec > 0 {
					return strconv.Itoa(sec)
				}
				return "off"
			},
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return strings.TrimSpace(testkit.MustRunTool(t, "swaync-client", "--get-dnd", "--skip-wait"))
			},
			setDisplay: wlrLayout,
		},
		noWallpaperMode: true,
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "true",
		resumed:      "false",
		canClear:     true,
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		sleepSec:     10800,
		autoLockSec:  3000,
		moveMonitor:  moveByProfile,
		locked:       processRuns("swaylock"),
		// swaylock does not listen to logind; it unlocks on SIGUSR1.
		unlock: func(t *testing.T) {
			t.Helper()
			testkit.MustRunTool(t, "pkill", "-USR1", "-x", "swaylock")
		},
	}
}

// swayCursor asks Sway for the cursor variables that it gives to the programs it starts.
func swayCursor(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "env")
	testkit.MustRunTool(t, "swaymsg", "exec", "env > "+file+".tmp && mv "+file+".tmp "+file)
	var data []byte
	testkit.WaitForCondition(t, "Sway to run env", 5*time.Second, func() bool {
		var err error
		data, err = os.ReadFile(file)
		return err == nil
	})
	values := map[string]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			values[k] = v
		}
	}
	return values["XCURSOR_THEME"] + " " + values["XCURSOR_SIZE"]
}

func wlrLayout(t *testing.T) string {
	t.Helper()
	var outputs []struct {
		Name     string `json:"name"`
		Enabled  bool   `json:"enabled"`
		Position struct {
			X int `json:"x"`
			Y int `json:"y"`
		} `json:"position"`
	}
	out := testkit.MustRunTool(t, "wlr-randr", "--json")
	if err := json.Unmarshal([]byte(out), &outputs); err != nil {
		t.Fatalf("decode wlr-randr: %v\n%s", err, out)
	}
	var screens []string
	for _, o := range outputs {
		if o.Enabled {
			screens = append(screens, o.Name+"@"+strconv.Itoa(o.Position.X)+","+strconv.Itoa(o.Position.Y))
		}
	}
	slices.Sort(screens)
	return strings.Join(screens, " ")
}

// The image also has Dunst, which D-Bus could start instead.
func TestSwayNotificationDaemonIsSwaync(t *testing.T) {
	requireDesktop(t, "sway")
	if got := notificationServer(t); !strings.Contains(got, `"SwayNotificationCenter"`) {
		t.Fatalf("notification server = %s, want SwayNotificationCenter", got)
	}
}

func TestSwayCursorReturnsToConfigAfterReload(t *testing.T) {
	spec := requireDesktop(t, "sway")
	read := spec.reader(t, setCursor)
	theme := spec.cursorTheme(t)

	testkit.MustRunConf(t, []string{"personalization", "cursor", "set", theme, "--size", "48"})
	waitDesktop(t, "cursor", read, equals(theme+" 48"))

	testkit.MustRunTool(t, "swaymsg", "reload")
	// The cursor in the VM image's Sway config.
	waitDesktop(t, "cursor", read, equals("Adwaita 24"))
}
