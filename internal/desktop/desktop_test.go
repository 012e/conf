package desktop_test

import (
	"errors"
	"slices"
	"testing"

	"conf/internal/desktop"
)

func env(kv map[string]string) desktop.Getenv {
	return func(k string) string { return kv[k] }
}

func TestIs(t *testing.T) {
	t.Parallel()
	ubuntu := env(map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"})
	if !desktop.Is(ubuntu, "kde", "gnome") || desktop.Is(ubuntu, "kde") || desktop.Is(env(nil), "") {
		t.Error("unexpected desktop match")
	}
}

func TestProbes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		env         map[string]string
		x11, plasma bool
	}{
		"plasma x11":     {map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "6", "DISPLAY": ":0"}, true, true},
		"plasma wayland": {map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, false, true},
		"plasma 5":       {map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "5"}, false, true},
		"plasma 4":       {map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "4"}, false, false},
		"console":        {nil, false, false},
	} {
		if got := desktop.ProbeX11(env(tc.env), "xset").OK; got != tc.x11 {
			t.Errorf("%s: ProbeX11 = %v", name, got)
		}
		if got := desktop.ProbePlasma(env(tc.env)).OK; got != tc.plasma {
			t.Errorf("%s: ProbePlasma = %v", name, got)
		}
	}
}

func TestPlasmaVersion(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		version string
		tools   []string
		want    int
	}{
		"says 5":          {"5", []string{"kreadconfig6"}, 5},
		"says 6":          {"6", []string{"kreadconfig5"}, 6},
		"only KF5 tools":  {"", []string{"kreadconfig5"}, 5},
		"both tool sets":  {"", []string{"kreadconfig5", "kreadconfig6"}, 6},
		"no KConfig tool": {"", nil, 6},
	} {
		lookPath := func(tool string) (string, error) {
			if slices.Contains(tc.tools, tool) {
				return tool, nil
			}
			return "", errors.New("not found")
		}
		if got := desktop.PlasmaVersion(env(map[string]string{"KDE_SESSION_VERSION": tc.version}), lookPath); got != tc.want {
			t.Errorf("%s: PlasmaVersion = %d, want %d", name, got, tc.want)
		}
	}
}
