//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// waitDesktop polls a setting read from the desktop itself until ok accepts it.
func waitDesktop(t *testing.T, what string, read func() string, ok func(string) bool) {
	t.Helper()
	var got string
	for range 50 {
		if got = read(); ok(got) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("desktop %s = %q after conf reported success", what, got)
}

func requireLiveDesktop(t *testing.T) {
	t.Helper()
	requireDesktopSession(t, "", "")
	if !isVME2E() {
		t.Skip("modifies the real user session; requires desktop VM (CONF_E2E_VM=1)")
	}
}

func readKConfig(t *testing.T, file, group, key string) string {
	t.Helper()
	return strings.TrimSpace(testkit.MustRunTool(t, "kreadconfig6", "--file", file, "--group", group, "--key", key))
}

func contains(want string) func(string) bool {
	return func(got string) bool { return strings.Contains(got, want) }
}

func TestDesktopWallpaperApplied(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)

	read := func() string {
		if e2eDE() == "gnome" {
			return runGsettings(t, nil, "get", "org.gnome.desktop.background", "picture-uri")
		}
		return testkit.MustRunTool(t, "busctl", "--user", "--json=short", "call",
			"org.kde.plasmashell", "/PlasmaShell", "org.kde.PlasmaShell", "wallpaper", "u", "0")
	}
	wall := writeTestPNG(t, "live wall.png")
	testkit.MustRunConf(t, []string{"personalization", "background", "set", wall, "--mode", "fit"})
	waitDesktop(t, "wallpaper", read, contains("live%20wall.png"))

	st := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "get"}).Stdout)
	if len(st.Entries) != 1 || st.Entries[0].Path != wall || st.Entries[0].Mode != domain.BackgroundModeFit {
		t.Fatalf("background state = %+v", st)
	}
}

func TestDesktopColorSchemeApplied(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)

	read := func() string {
		if e2eDE() == "gnome" {
			return runGsettings(t, nil, "get", "org.gnome.desktop.interface", "color-scheme")
		}
		// Plasma removes the key when the scheme is its default, Breeze Light.
		return strings.TrimSpace(testkit.MustRunTool(t, "kreadconfig6", "--file", "kdeglobals", "--group", "General",
			"--key", "ColorScheme", "--default", "BreezeLight"))
	}
	want := map[string]string{"dark": "prefer-dark", "light": "prefer-light"}
	if e2eDE() == "kde" {
		want = map[string]string{"dark": "BreezeDark", "light": "BreezeLight"}
	}
	for _, scheme := range []string{"dark", "light"} {
		testkit.MustRunConf(t, []string{"personalization", "color-scheme", "set", scheme})
		waitDesktop(t, "color scheme", read, contains(want[scheme]))
	}
}

func TestDesktopNotificationsPaused(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)

	paused := func() string {
		if e2eDE() == "gnome" {
			return runGsettings(t, nil, "get", "org.gnome.desktop.notifications", "show-banners")
		}
		// Ask the running plasmashell, which must have noticed the change to its config file.
		return testkit.MustRunTool(t, "busctl", "--user", "get-property", "org.freedesktop.Notifications",
			"/org/freedesktop/Notifications", "org.freedesktop.Notifications", "Inhibited")
	}
	on, off := "false", "true"
	if e2eDE() == "kde" {
		on, off = "b true", "b false"
		// The shell provides the service only once its notification widget has loaded, some time after login.
		deadline := time.Now().Add(45 * time.Second)
		for !dbusNameHasOwner(t, false, "org.freedesktop.Notifications") {
			if time.Now().After(deadline) {
				t.Fatalf("plasmashell does not provide org.freedesktop.Notifications; session bus:\n%s",
					testkit.MustRunTool(t, "busctl", "--user", "list", "--no-pager"))
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	t.Cleanup(func() { _ = testkit.RunConf(t, []string{"notify", "resume"}) })
	testkit.MustRunConf(t, []string{"notify", "pause"})
	waitDesktop(t, "do not disturb", paused, contains(on))
	testkit.MustRunConf(t, []string{"notify", "resume"})
	waitDesktop(t, "do not disturb", paused, contains(off))
}

func TestDesktopScreenLockerApplied(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	requireDesktopSession(t, "kde", "")

	// Far longer than the test run, so the VM never locks.
	testkit.MustRunConf(t, []string{"session", "screensaver", "set", "3h"})
	if got := readKConfig(t, "kscreenlockerrc", "Daemon", "Timeout"); got != "180" {
		t.Fatalf("Plasma lock timeout = %q, want 180", got)
	}
	testkit.MustRunConf(t, []string{"session", "screensaver", "off"})
	if got := readKConfig(t, "kscreenlockerrc", "Daemon", "Autolock"); got != "false" {
		t.Fatalf("Plasma Autolock = %q, want false", got)
	}
}

// TestDesktopDisplayProfile sends the current layout through the desktop's own display API.
func TestDesktopDisplayProfile(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	lockExclusive(t, &xvfbDisplayMu)

	env := testkit.WithEnv("AUTORANDR_PROFILE_FOLDER", filepath.Join(t.TempDir(), "profiles"))
	layout := func() []domain.DisplayScreen {
		return testkit.MustJSON[[]domain.DisplayScreen](t, testkit.MustRunConf(t, []string{"--json", "display", "arrange"}, env).Stdout)
	}
	before := layout()
	if len(before) == 0 || !before[0].Enabled || before[0].Width <= 0 {
		t.Fatalf("layout = %+v, want an enabled screen", before)
	}

	testkit.MustRunConf(t, []string{"display", "profile", "save", "live"}, env)
	testkit.MustRunConf(t, []string{"display", "profile", "apply", "live"}, env)
	if after := layout(); len(after) != len(before) || after[0] != before[0] {
		t.Fatalf("layout after applying the saved profile = %+v, want %+v", after, before)
	}
	got := testkit.MustJSON[struct {
		Profile string `json:"profile"`
	}](t, testkit.MustRunConf(t, []string{"--json", "display", "profile", "get"}, env).Stdout)
	if got.Profile != "live" {
		t.Fatalf("active profile = %q, want live", got.Profile)
	}
}
