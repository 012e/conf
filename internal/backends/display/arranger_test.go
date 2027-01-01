package display

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
)

// toolRunner fakes one display tool: reads return json, writes are recorded.
type toolRunner struct {
	json     string
	after    string // replaces json after a successful write, if set
	writeOut string
	writeErr error
	writes   [][]string
}

func (r *toolRunner) Run(_ string, args ...string) (string, error) {
	if len(args) == 1 && (args[0] == "--json" || args[0] == "-j") {
		return r.json, nil
	}
	r.writes = append(r.writes, args)
	if r.writeErr == nil && r.after != "" {
		r.json = r.after
	}
	return r.writeOut, r.writeErr
}

func (r *toolRunner) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }

const wlrFixture = `[
  {"name": "eDP-1", "description": "Panel", "make": "AU Optronics", "model": "0x403D", "serial": null, "enabled": true,
   "modes": [{"width": 1920, "height": 1080, "refresh": 60.007999, "preferred": true, "current": true},
             {"width": 1280, "height": 720, "refresh": 60.000000, "preferred": false, "current": false}],
   "position": {"x": 0, "y": 0}, "transform": "normal", "scale": 1.500000, "adaptive_sync": false},
  {"name": "DP-1", "make": "Dell Inc.", "model": "U2720Q", "serial": "ABC123", "enabled": true,
   "modes": [{"width": 2560, "height": 1440, "refresh": 59.951000, "preferred": true, "current": false},
             {"width": 2560, "height": 1440, "refresh": 143.998001, "preferred": false, "current": true}],
   "position": {"x": 1280, "y": 0}, "transform": "90", "scale": 1.000000, "adaptive_sync": null},
  {"name": "HDMI-A-1", "make": "LG", "model": "TV", "serial": "9", "enabled": false,
   "modes": [{"width": 3840, "height": 2160, "refresh": 30.000000, "preferred": true, "current": false}]}
]`

func wlrBackend(t *testing.T, r *toolRunner, dir string) *layoutBackend {
	t.Helper()
	env := map[string]string{"AUTORANDR_PROFILE_FOLDER": dir, "WAYLAND_DISPLAY": "wayland-1"}
	d, err := WlrRandrFactoryWithEnv(r, func(k string) string { return env[k] }).New()
	if err != nil {
		t.Fatal(err)
	}
	b := d.(*layoutBackend)
	b.lidClosed = func(string) bool { return false }
	return b
}

func TestPickMode(t *testing.T) {
	t.Parallel()
	modes := []videoMode{
		{id: "a", width: 1920, height: 1080, refresh: 60, preferred: true},
		{id: "b", width: 1920, height: 1080, refresh: 144, variable: true},
		{id: "c", width: 1920, height: 1080, refresh: 144},
		{id: "d", width: 1280, height: 720, refresh: 60, current: true},
	}
	tests := []struct {
		name          string
		width, height int
		refresh, want string
	}{
		{"no size takes current", 0, 0, "", "d"},
		{"other size takes preferred", 1920, 1080, "", "a"},
		{"nearest refresh prefers fixed rate", 1920, 1080, "143.9", "c"},
		{"hz suffix", 1920, 1080, "59.00Hz", "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := pickMode(modes, tc.width, tc.height, tc.refresh)
			if err != nil || got.id != tc.want {
				t.Fatalf("pickMode = %q, %v; want %q", got.id, err, tc.want)
			}
		})
	}
	if _, err := pickMode(modes, 800, 600, ""); err == nil {
		t.Fatal("expected an error for a missing resolution")
	}
	if _, err := pickMode(modes, 1920, 1080, "fast"); err == nil {
		t.Fatal("expected an error for an invalid refresh rate")
	}
}

func TestWlrRandrLayout(t *testing.T) {
	t.Parallel()
	b := wlrBackend(t, &toolRunner{json: wlrFixture}, t.TempDir())
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.DisplayScreen{
		{Name: "eDP-1", Enabled: true, Width: 1920, Height: 1080, Refresh: "60.01", Rotate: "normal", Scale: 1.5},
		{Name: "DP-1", Enabled: true, X: 1280, Width: 2560, Height: 1440, Refresh: "144.00", Rotate: "left", Scale: 1},
		{Name: "HDMI-A-1", Width: 3840, Height: 2160, Refresh: "30.00", Rotate: "normal", Scale: 1},
	}
	if !slices.Equal(screens, want) {
		t.Fatalf("GetLayout =\n%+v\nwant\n%+v", screens, want)
	}
}

func TestWlrRandrApplyLayout(t *testing.T) {
	t.Parallel()
	r := &toolRunner{json: strings.Replace(wlrFixture, `"transform": "90"`, `"transform": "flipped-90"`, 1)}
	b := wlrBackend(t, r, t.TempDir())
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	screens[0].Enabled = false
	screens[2].Enabled, screens[2].X, screens[2].Rotate = true, 2720, "right"
	if err := b.ApplyLayout(screens, false); err != nil {
		t.Fatal(err)
	}
	// Positions are shifted to the origin, and the unchanged flipped transform is kept.
	want := "--output eDP-1 --off " +
		"--output DP-1 --on --mode 2560x1440@143.998Hz --pos 0,0 --transform flipped-90 --scale 1 " +
		"--output HDMI-A-1 --on --mode 3840x2160@30.000Hz --pos 1440,0 --transform 270 --scale 1"
	if got := strings.Join(r.writes[0], " "); len(r.writes) != 1 || got != want {
		t.Fatalf("writes = %d: %s\nwant %s", len(r.writes), got, want)
	}
}

func TestLayoutRejected(t *testing.T) {
	t.Parallel()
	off := func(name string) domain.DisplayScreen { return domain.DisplayScreen{Name: name} }
	tests := []struct {
		name    string
		screens []domain.DisplayScreen
		want    string
	}{
		{"empty", nil, "no screens"},
		{"all disabled", []domain.DisplayScreen{off("eDP-1"), off("DP-1")}, "at least one screen"},
		{"unknown output", []domain.DisplayScreen{{Name: "DP-9", Enabled: true}}, `unknown output "DP-9"`},
		{"bad mode", []domain.DisplayScreen{{Name: "DP-1", Enabled: true, Width: 800, Height: 600}}, "no 800x600 mode"},
		{"bad rotation", []domain.DisplayScreen{{Name: "DP-1", Enabled: true, Rotate: "sideways"}}, "unknown rotation"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &toolRunner{json: wlrFixture}
			err := wlrBackend(t, r, t.TempDir()).ApplyLayout(tc.screens, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if len(r.writes) != 0 {
				t.Fatalf("unexpected write: %v", r.writes)
			}
		})
	}
}

func TestLayoutProfiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	r := &toolRunner{json: wlrFixture}
	b := wlrBackend(t, r, dir)
	if err := b.SaveProfile("desk", false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveProfile("desk", false, false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second save = %v", err)
	}
	if err := b.SaveProfile("desk", true, false); err != nil {
		t.Fatal(err)
	}
	status, err := b.Status()
	if err != nil || status.ActiveProfile != "desk" {
		t.Fatalf("Status = %+v, %v", status, err)
	}
	res, err := b.AutoProfile(domain.DisplayApplyOptions{})
	if err != nil || res.Changed || res.Profile != "desk" {
		t.Fatalf("AutoProfile on a matching layout = %+v, %v", res, err)
	}

	// The same monitors on renamed connectors, one of them moved.
	r.json = strings.NewReplacer(`"DP-1"`, `"DP-3"`, `"x": 1280`, `"x": 5000`).Replace(wlrFixture)
	detected, err := b.DetectedProfiles(false)
	if err != nil || !slices.Equal(detected, []string{"desk"}) {
		t.Fatalf("DetectedProfiles = %v, %v", detected, err)
	}
	res, err = b.AutoProfile(domain.DisplayApplyOptions{DryRun: true})
	if err != nil || !res.Changed || !res.DryRun || len(res.Actions) != 3 || len(r.writes) != 0 {
		t.Fatalf("dry run = %+v, %v, writes %v", res, err, r.writes)
	}
	if !strings.Contains(res.Actions[1], "enable DP-3 2560x1440 at 144.00Hz position 1280,0 rotation left") {
		t.Fatalf("actions = %q", res.Actions)
	}

	r.writeErr = errors.New("failed to apply configuration")
	res, err = b.ApplyProfile("desk", domain.DisplayApplyOptions{})
	if err == nil || res.Changed {
		t.Fatalf("failed apply = %+v, %v", res, err)
	}
	r.writeErr = nil
	res, err = b.ApplyProfile("desk", domain.DisplayApplyOptions{Skip: []string{"pos", "gamma"}})
	if err != nil || !res.Changed || !slices.Contains(r.writes[len(r.writes)-1], "5000,0") {
		t.Fatalf("apply skipping pos = %+v, %v, %v", res, err, r.writes)
	}

	// Another monitor: nothing matches, so only the default applies, and it needs its monitors.
	r.json = strings.Replace(wlrFixture, "ABC123", "OTHER", 1)
	if res, err = b.AutoProfile(domain.DisplayApplyOptions{}); err != nil || res.Profile != "" {
		t.Fatalf("AutoProfile without match = %+v, %v", res, err)
	}
	res, err = b.AutoProfile(domain.DisplayApplyOptions{DefaultProfile: "desk", Force: true})
	if err != nil || !res.Fallback || !res.Changed {
		t.Fatalf("default profile = %+v, %v", res, err)
	}
	if _, err = b.AutoProfile(domain.DisplayApplyOptions{DefaultProfile: "nope"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing default = %v", err)
	}
	r.json = strings.NewReplacer(`"DP-1"`, `"DP-3"`, "ABC123", "OTHER").Replace(wlrFixture)
	if _, err = b.ApplyProfile("desk", domain.DisplayApplyOptions{}); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("apply with a missing monitor = %v", err)
	}
}

func TestLayoutProfilesShareDirectoryWithAutorandr(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, file string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, file), []byte("output eDP-1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("both", "config")
	write("both", "setup")
	write("xonly", "config")
	write("xonly", "setup")
	b := wlrBackend(t, &toolRunner{json: wlrFixture}, dir)

	if names, err := b.ListProfiles(); err != nil || len(names) != 0 {
		t.Fatalf("autorandr profiles listed: %v, %v", names, err)
	}
	if err := b.RemoveProfile("xonly"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove autorandr profile = %v", err)
	}
	for _, name := range []string{"both", "mine"} {
		if err := b.SaveProfile(name, false, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("mine", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveProfile("alias"); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveProfile("both"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "both", "config")); err != nil {
		t.Fatalf("autorandr profile destroyed: %v", err)
	}
	if err := b.RemoveProfile("mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mine")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty profile directory left behind: %v", err)
	}

	// The xrandr backend must leave layout.json alone.
	if err := b.SaveProfile("both", false, false); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProfile(dir, "both"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProfile(dir, "both"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("xrandr removing a layout-only profile = %v", err)
	}
	if names, err := b.ListProfiles(); err != nil || !slices.Equal(names, []string{"both"}) {
		t.Fatalf("ListProfiles = %v, %v", names, err)
	}
}

func TestLayoutLidClosed(t *testing.T) {
	t.Parallel()
	r := &toolRunner{json: wlrFixture}
	b := wlrBackend(t, r, t.TempDir())
	if err := b.SaveProfile("docked", false, false); err != nil {
		t.Fatal(err)
	}
	b.lidClosed = func(name string) bool { return name == "eDP-1" }
	if screens, err := b.GetLayout(false); err != nil || len(screens) != 2 {
		t.Fatalf("GetLayout = %+v, %v", screens, err)
	}
	if screens, err := b.GetLayout(true); err != nil || len(screens) != 3 {
		t.Fatalf("GetLayout ignoring the lid = %+v, %v", screens, err)
	}
	if _, err := b.ApplyProfile("docked", domain.DisplayApplyOptions{}); err == nil {
		t.Fatal("expected the closed panel to count as not connected")
	}
}

func TestWlrRandrProbe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, desktop, wayland, json string
		ok                           bool
	}{
		{"sway", "sway", "wayland-1", "[]", true},
		{"x11", "i3", "", "[]", false},
		{"gnome", "ubuntu:GNOME", "wayland-0", "[]", false},
		{"kde", "KDE", "wayland-0", "[]", false},
		{"unsupported compositor", "x", "wayland-0", "not json", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop, "WAYLAND_DISPLAY": tc.wayland}
			f := WlrRandrFactoryWithEnv(&toolRunner{json: tc.json}, func(k string) string { return env[k] })
			if res := f.Probe(); res.OK != tc.ok {
				t.Fatalf("Probe = %+v", res)
			}
		})
	}
}
