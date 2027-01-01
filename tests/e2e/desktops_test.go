//go:build e2e

// The desktop tests are written once. A desktop adds a desktop_<name>_test.go file with
// its spec and its own tests, and one line in desktopSpecs.
package e2e

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// desktopSpecs builds the spec of each desktop, which may differ between sessions.
var desktopSpecs = map[string]func(session string) desktopSpec{
	"gnome":    gnomeSpec,
	"kde":      kdeSpec,
	"i3":       i3Spec,
	"sway":     swaySpec,
	"lxqt":     lxqtSpec,
	"lxde":     lxdeSpec,
	"xfce":     xfceSpec,
	"cinnamon": cinnamonSpec,
	"mate":     mateSpec,
}

// The settings that every desktop with a backend for them must read back, with the format
// that its reader returns.
const (
	setWallpaper     = "wallpaper"     // contains the percent-encoded or plain path
	setCursor        = "cursor"        // "theme size"
	setColorScheme   = "color-scheme"  // the desktop's own value, see desktopSpec.colorSchemes
	setPortal        = "portal"        // "v u 1" (dark) or "v u 2" (light)
	setScreenOff     = "screen-off"    // "ac/battery" seconds, 0 for never
	setSleep         = "sleep"         // "ac/battery" seconds, 0 for never
	setAutoLock      = "autolock"      // seconds, or "off"
	setNotifications = "notifications" // see desktopSpec.paused and resumed
	setDisplay       = "display"       // "name@x,y ..." of the enabled outputs, sorted
)

// The timers whose effect visual_test.go checks on screen, as keys of desktopSpec.shortestSec.
const (
	seeScreenOff = "see-screen-off"
	seeAutoLock  = "see-autolock"
	seeSleep     = "see-sleep"
)

// commonBackends are the doctor selections that do not depend on the desktop.
var commonBackends = map[string]string{
	"audio":        "wpctl",
	"power":        "powerprofilesctl",
	"default-apps": "mimeapps",
	"default-dirs": "user-dirs",
}

// reader asks the desktop, not conf, what a setting is.
type reader func(t *testing.T) string

type desktopSpec struct {
	backends map[string]string // expected doctor selection; "" for none
	services []string          // session D-Bus names that must be owned
	read     map[string]reader // setting -> reader

	colorSchemes    map[domain.ColorSchemePreference]string
	paused, resumed string
	canClear        bool
	// cursorTheme returns a theme to switch to, creating it if needed.
	cursorTheme func(t *testing.T) string
	// Timeouts far longer than the test run, so the VM never blanks, locks or suspends.
	screenOffSec, sleepSec, autoLockSec int
	splitIdle                           map[string]bool // timers with separate AC and battery values
	// moveMonitor moves the second monitor without using the saved profile "live".
	moveMonitor func(t *testing.T, profileDir string, env testkit.EnvOption)

	// shortestSec is the shortest timeout that a see* timer accepts; 5 if not listed.
	shortestSec map[string]int
	// locked reports whether the screen is locked; nil reads the session's LockedHint.
	locked func(t *testing.T) bool
	// locksWithScreen is set where the screen locks when it turns off, and has no lock
	// timeout of its own.
	locksWithScreen bool
	// sessionIdle makes the session count as idle as soon as possible, and returns how long
	// that takes, for desktops that start the sleep timeout only then.
	sessionIdle func(t *testing.T) time.Duration
	// noWallpaperMode is set where the wallpaper tool cannot report the mode.
	noWallpaperMode bool
	// lockArgs are added to `conf session screensaver` for see-autolock, where the
	// auto-detected tool does not lock the screen.
	lockArgs []string
	// unlock unlocks the screen; nil asks logind.
	unlock func(t *testing.T)
}

// requireLiveDesktop returns the spec of the desktop VM the test runs in.
func requireLiveDesktop(t *testing.T) desktopSpec {
	t.Helper()
	if !isVME2E() {
		t.Skip("modifies the real user session; requires desktop VM (CONF_E2E_VM=1)")
	}
	build, ok := desktopSpecs[e2eDE()]
	if !ok {
		t.Fatalf("no desktop spec for CONF_E2E_DE=%q", e2eDE())
	}
	spec := build(e2eSession())
	backends := maps.Clone(commonBackends)
	maps.Copy(backends, spec.backends)
	spec.backends = backends
	return spec
}

// requireDesktop is requireLiveDesktop for a test of one desktop only.
func requireDesktop(t *testing.T, de string) desktopSpec {
	t.Helper()
	if e2eDE() != de {
		t.Skipf("requires CONF_E2E_DE=%q (got %q)", de, e2eDE())
	}
	return requireLiveDesktop(t)
}

// refuses reports whether the desktop has no backend for domain. It then checks that the
// conf command args fails: conf must never report success without an effect.
func (s desktopSpec) refuses(t *testing.T, domain string, args ...string) bool {
	t.Helper()
	if s.backends[domain] != "" {
		return false
	}
	testkit.AssertCleanJSONError(t, testkit.RunConf(t, append([]string{"--json"}, args...)), 1, "no available backend")
	return true
}

// reader returns the reader of a setting. A desktop without one fails rather than skips,
// so that no test is left out by accident.
func (s desktopSpec) reader(t *testing.T, setting string) reader {
	t.Helper()
	read, ok := s.read[setting]
	if !ok {
		t.Fatalf("desktop %q has no reader for %q", e2eDE(), setting)
	}
	return read
}

// waitDesktop polls a setting read from the desktop itself until ok accepts it.
func waitDesktop(t *testing.T, what string, read reader, ok func(string) bool) {
	t.Helper()
	var got string
	for range 50 {
		if got = read(t); ok(got) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("desktop %s = %q after conf reported success", what, got)
}

func equals(want string) func(string) bool {
	return func(got string) bool { return got == want }
}

func contains(want string) func(string) bool {
	return func(got string) bool { return strings.Contains(got, want) }
}

// configValue returns the raw value of a key in an INI file under ~/.config, or "".
func configValue(t *testing.T, file, section, key string) string {
	t.Helper()
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(config, file))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	current := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if name, ok := strings.CutPrefix(line, "["); ok {
			current = strings.TrimSuffix(name, "]")
		} else if k, value, ok := strings.Cut(line, "="); ok && current == section && k == key {
			return value
		}
	}
	return ""
}

func gsettingsValue(t *testing.T, schema, key string) string {
	t.Helper()
	return runGsettings(t, nil, "get", schema, key)
}

// readKConfig returns def when the key is not set.
func readKConfig(t *testing.T, file, key, def string, groups ...string) string {
	t.Helper()
	args := []string{"--file", file, "--key", key, "--default", def}
	for _, g := range groups {
		args = append(args, "--group", g)
	}
	return strings.TrimSpace(testkit.MustRunTool(t, "kreadconfig6", args...))
}

var reXsetTimeout = regexp.MustCompile(`Screen Saver:[^\n]*\n(?:[^\n]*\n)*?\s*timeout:\s*(\d+)`)

// xsetAutoLock reads the X server's screensaver timeout.
func xsetAutoLock(t *testing.T) string {
	t.Helper()
	out := testkit.MustRunTool(t, "xset", "q")
	m := reXsetTimeout.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no screensaver timeout in xset q:\n%s", out)
	}
	if m[1] == "0" {
		return "off"
	}
	return m[1]
}

// portalColorScheme reads what apps see. It returns errors as the value, so that waiting
// covers the portal being started by the first call.
func portalColorScheme(t *testing.T) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "busctl", "--user", "call",
		"org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings",
		"ReadOne", "ss", "org.freedesktop.appearance", "color-scheme").CombinedOutput()
	if err != nil {
		return err.Error() + ": " + string(out)
	}
	return strings.TrimSpace(string(out))
}
