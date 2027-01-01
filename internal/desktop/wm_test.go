package desktop_test

import (
	"testing"

	"conf/internal/desktop"
)

func TestStandaloneAndCompositor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		env        map[string]string
		standalone bool
		compositor string
	}{
		{map[string]string{"XDG_CURRENT_DESKTOP": "LXDE"}, true, ""},
		{map[string]string{"XDG_CURRENT_DESKTOP": "X-Cinnamon"}, false, ""},
		{map[string]string{"XDG_CURRENT_DESKTOP": "Budgie:GNOME"}, false, ""},
		{map[string]string{"XDG_CURRENT_DESKTOP": "labwc:wlroots", "SWAYSOCK": "/s"}, true, desktop.CompositorLabwc},
		{map[string]string{"HYPRLAND_INSTANCE_SIGNATURE": "x"}, true, desktop.CompositorHyprland},
		{map[string]string{"NIRI_SOCKET": "/n"}, true, desktop.CompositorNiri},
		{map[string]string{"SWAYSOCK": "/s"}, true, desktop.CompositorSway},
	}
	for _, tc := range tests {
		getenv := func(k string) string { return tc.env[k] }
		if got := desktop.ProbeStandalone(getenv).OK; got != tc.standalone {
			t.Errorf("%v: standalone = %v", tc.env, got)
		}
		if got := desktop.Compositor(getenv); got != tc.compositor {
			t.Errorf("%v: compositor = %q", tc.env, got)
		}
	}
}
