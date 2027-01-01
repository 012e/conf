//go:build e2e

package e2e

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// savedScreen is one screen of conf's layout.json.
type savedScreen struct {
	Monitor json.RawMessage      `json:"monitor"`
	Screen  domain.DisplayScreen `json:"screen"`
}

// moveByProfile moves the second monitor by applying a copy of the profile "live" with
// other positions, for backends that save their profiles as layout.json.
func moveByProfile(t *testing.T, dir string, env testkit.EnvOption) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "live", "layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	var profile struct {
		Screens []savedScreen `json:"screens"`
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatalf("decode layout.json: %v\n%s", err, data)
	}
	if len(profile.Screens) != 2 {
		t.Fatalf("layout.json has %d screens, want 2:\n%s", len(profile.Screens), data)
	}
	slices.SortFunc(profile.Screens, func(a, b savedScreen) int {
		return strings.Compare(a.Screen.Name, b.Screen.Name)
	})
	first, second := &profile.Screens[0].Screen, &profile.Screens[1].Screen
	// Beside the first monitor, or below it if it is already there: Mutter requires
	// screens to touch and to start at 0,0.
	scale := cmp.Or(first.Scale, 1)
	width, height := int(float64(first.Width)/scale), int(float64(first.Height)/scale)
	beside := second.X == first.X+width && second.Y == first.Y
	first.X, first.Y = 0, 0
	second.X, second.Y = width, 0
	if beside {
		second.X, second.Y = 0, height
	}

	moved, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "moved"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "moved", "layout.json"), moved, 0o644); err != nil {
		t.Fatal(err)
	}
	testkit.MustRunConf(t, []string{"display", "profile", "apply", "moved"}, env)
}

// moveByXrandr moves the second monitor with xrandr itself, for its backend, whose
// profiles are not layout.json. Below the first differs from clones and from side by side.
func moveByXrandr(t *testing.T, _ string, _ testkit.EnvOption) {
	t.Helper()
	testkit.MustRunTool(t, "xrandr", "--output", "Virtual-2", "--below", "Virtual-1")
}

func TestDesktopDisplayProfile(t *testing.T) {
	spec := requireLiveDesktop(t)
	read := spec.reader(t, setDisplay)

	dir := t.TempDir()
	env := testkit.WithEnv("AUTORANDR_PROFILE_FOLDER", dir)
	screens := testkit.MustJSON[[]domain.DisplayScreen](t, testkit.MustRunConf(t, []string{"--json", "display", "arrange"}, env).Stdout)
	// run-desktop.py plugs in the second monitor.
	if len(screens) != 2 || !screens[0].Enabled || !screens[1].Enabled {
		t.Fatalf("layout = %+v, want two enabled screens", screens)
	}
	before := read(t)

	testkit.MustRunConf(t, []string{"display", "profile", "save", "live"}, env)
	t.Cleanup(func() { _ = testkit.RunConf(t, []string{"display", "profile", "apply", "live"}, env) })
	spec.moveMonitor(t, dir, env)
	waitDesktop(t, "layout", read, func(got string) bool { return got != before })

	testkit.MustRunConf(t, []string{"display", "profile", "apply", "live"}, env)
	waitDesktop(t, "layout", read, equals(before))
	got := testkit.MustJSON[struct {
		Profile string `json:"profile"`
	}](t, testkit.MustRunConf(t, []string{"--json", "display", "profile", "get"}, env).Stdout)
	if got.Profile != "live" {
		t.Fatalf("active profile = %q, want live", got.Profile)
	}
}
