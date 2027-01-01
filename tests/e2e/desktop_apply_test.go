//go:build e2e

package e2e

import (
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// The tests in the desktop_*_test.go files change the real session, so none of them is
// parallel: Go runs them one at a time.

func TestDesktopWallpaper(t *testing.T) {
	spec := requireLiveDesktop(t)
	read := spec.reader(t, setWallpaper)
	get := restoreWallpaperOnCleanup(t)

	wall := writeTestPNG(t, "live wall.png")
	testkit.MustRunConf(t, []string{"personalization", "background", "set", wall, "--mode", "fit"})
	waitDesktop(t, "wallpaper", read, contains("live%20wall.png"))

	if st := get(); len(st.Entries) != 1 || st.Entries[0].Path != wall ||
		!spec.noWallpaperMode && st.Entries[0].Mode != domain.BackgroundModeFit {
		t.Fatalf("background state = %+v", st)
	}
}

// restoreWallpaperOnCleanup returns the function that reads conf's wallpaper state.
func restoreWallpaperOnCleanup(t *testing.T) (get func() domain.BackgroundState) {
	t.Helper()
	get = func() domain.BackgroundState {
		t.Helper()
		return testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "get"}).Stdout)
	}
	orig := get()
	t.Cleanup(func() {
		// The default wallpaper may point to a file that is not installed.
		if len(orig.Entries) > 0 && orig.Entries[0].Path != "" {
			args := []string{"personalization", "background", "set", orig.Entries[0].Path}
			if mode := orig.Entries[0].Mode; mode != "" {
				args = append(args, "--mode", string(mode))
			}
			_ = testkit.RunConf(t, args)
		}
	})
	return get
}

func TestDesktopColorScheme(t *testing.T) {
	spec := requireLiveDesktop(t)
	if spec.refuses(t, "color-scheme", "personalization", "color-scheme", "set", "dark") {
		return
	}
	read := spec.reader(t, setColorScheme)
	portal := spec.reader(t, setPortal)

	orig := testkit.MustJSON[domain.ColorSchemeState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "color-scheme", "get"}).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"personalization", "color-scheme", "set", string(orig.Scheme)})
	})

	for _, tc := range []struct {
		scheme domain.ColorSchemePreference
		portal string
	}{{domain.ColorSchemeDark, "v u 1"}, {domain.ColorSchemeLight, "v u 2"}} {
		testkit.MustRunConf(t, []string{"personalization", "color-scheme", "set", string(tc.scheme)})
		waitDesktop(t, "color scheme", read, equals(spec.colorSchemes[tc.scheme]))
		waitDesktop(t, "portal color scheme", portal, equals(tc.portal))
	}
}

func TestDesktopNotifications(t *testing.T) {
	spec := requireLiveDesktop(t)
	read := spec.reader(t, setNotifications)

	restorePauseOnCleanup(t)

	testkit.MustRunConf(t, []string{"notify", "pause"})
	waitDesktop(t, "do not disturb", read, equals(spec.paused))
	testkit.MustRunConf(t, []string{"notify", "resume"})
	waitDesktop(t, "do not disturb", read, equals(spec.resumed))

	if spec.canClear {
		testkit.MustRunConf(t, []string{"notify", "clear"})
		return
	}
	res := testkit.RunConf(t, []string{"--json", "notify", "clear"})
	testkit.AssertCleanJSONError(t, res, 1, "no way")
}

func restorePauseOnCleanup(t *testing.T) {
	t.Helper()
	orig := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, []string{"--json", "notify", "get"}).Stdout)
	t.Cleanup(func() {
		mode := "resume"
		if orig["paused"] {
			mode = "pause"
		}
		_ = testkit.RunConf(t, []string{"notify", mode})
	})
}
