package cursor_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/cursor"
	"conf/internal/domain"
)

type compositorRunner struct {
	calls []string
	fail  bool
}

func (*compositorRunner) LookPath(name string) (string, error) {
	if slices.Contains([]string{"swaymsg", "hyprctl", "riverctl"}, name) {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (r *compositorRunner) Run(name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if r.fail {
		return "", errors.New("boom")
	}
	return "ok", nil
}

func TestCompositorCursor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, desktop, theme, call, warning string
		fail, dry                           bool
	}{
		{name: "sway", desktop: "sway", theme: "Adwaita", call: "swaymsg seat * xcursor_theme Adwaita 32"},
		{name: "sway quotes spaces", desktop: "sway", theme: "My Theme", call: `swaymsg seat * xcursor_theme "My Theme" 32`},
		{name: "hyprland", desktop: "Hyprland", theme: "Adwaita", call: "hyprctl setcursor Adwaita 32"},
		{name: "river", desktop: "river", theme: "Adwaita", call: "riverctl xcursor-theme Adwaita 32"},
		{name: "niri", desktop: "niri", theme: "Adwaita", warning: "config.kdl"},
		{name: "labwc", desktop: "labwc", theme: "Adwaita", warning: "XCURSOR_THEME"},
		{name: "wayfire", desktop: "Wayfire", theme: "Adwaita", warning: "wayfire.ini"},
		{name: "injection", desktop: "sway", theme: "x; exec evil", warning: "not sent"},
		{name: "failure", desktop: "sway", theme: "Adwaita", fail: true, call: "swaymsg seat * xcursor_theme Adwaita 32", warning: "swaymsg failed"},
		{name: "dry run", desktop: "sway", theme: "Adwaita", dry: true},
		{name: "full desktop", desktop: "XFCE", theme: "Adwaita"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			env := map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop, "WAYLAND_DISPLAY": "wayland-1"}
			r := &compositorRunner{fail: tc.fail}
			b, err := cursor.XcursorFactoryWithEnv(r, func(k string) string { return env[k] },
				func() (string, error) { return home, nil }).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := b.SetCursor(domain.CursorSetOptions{Theme: tc.theme, Size: 32, DryRun: tc.dry})
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			for _, c := range r.calls {
				if !strings.HasPrefix(c, "gsettings") {
					calls = append(calls, c)
				}
			}
			if got := strings.Join(calls, "\n"); got != tc.call {
				t.Errorf("calls = %q, want %q", got, tc.call)
			}
			if !strings.Contains(strings.Join(st.Warnings, "\n"), tc.warning) {
				t.Errorf("warnings = %q, want %q", st.Warnings, tc.warning)
			}
		})
	}
}
