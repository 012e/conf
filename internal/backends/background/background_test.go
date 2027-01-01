package background

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeCall struct {
	name string
	args []string
}

type fakeRunner struct {
	bins    map[string]bool
	calls   []fakeCall
	handler func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	cp := make([]string, len(args))
	copy(cp, args)
	f.calls = append(f.calls, fakeCall{name: name, args: cp})
	if f.handler != nil {
		return f.handler(name, args...)
	}
	return "", nil
}

func makeEnv(home, state string, extra map[string]string) (func(string) string, func() (string, error)) {
	m := map[string]string{
		"DISPLAY":        ":0",
		"XDG_STATE_HOME": state,
	}
	maps.Copy(m, extra)
	return func(k string) string { return m[k] }, func() (string, error) { return home, nil }
}

func TestParseFehbg(t *testing.T) {
	t.Parallel()
	content := `#!/bin/sh
feh --no-fehbg --bg-fill --image-bg '#1e1e2e' '/home/user/my walls/nord.png'
`
	entries := ParseFehbg(content)
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Path != "/home/user/my walls/nord.png" || entries[0].Mode != domain.BackgroundModeFill || entries[0].Color != "#1e1e2e" {
		t.Errorf("unexpected entry: %+v", entries[0])
	}

	spanEntries := ParseFehbg("#!/bin/sh\nfeh --no-xinerama --bg-fill '/tmp/wide.jpg'\n")
	if len(spanEntries) != 1 || spanEntries[0].Mode != domain.BackgroundModeSpan {
		t.Errorf("expected span mode, got %+v", spanEntries)
	}
}

func TestFehBackend(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	state := t.TempDir()
	getenv, homeFn := makeEnv(home, state, nil)

	// Probe fails without DISPLAY.
	noDisp := func(string) string { return "" }
	f := FehFactoryWithEnv(&fakeRunner{bins: map[string]bool{"feh": true}}, noDisp, homeFn)
	if res := f.Probe(); res.OK || !strings.Contains(res.Reason, "DISPLAY") {
		t.Errorf("expected DISPLAY probe failure, got %+v", res)
	}

	// Probe fails without feh binary.
	f = FehFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, getenv, homeFn)
	if res := f.Probe(); res.OK || !strings.Contains(res.Reason, "not found in PATH") {
		t.Errorf("expected PATH probe failure, got %+v", res)
	}

	runner := &fakeRunner{bins: map[string]bool{"feh": true, "xsetroot": true}}
	f = FehFactoryWithEnv(runner, getenv, homeFn)
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected OK probe, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}

	// Set each mode.
	modes := map[domain.BackgroundMode][]string{
		domain.BackgroundModeFill:    {"--bg-fill"},
		domain.BackgroundModeFit:     {"--bg-max"},
		domain.BackgroundModeStretch: {"--bg-scale"},
		domain.BackgroundModeCenter:  {"--bg-center"},
		domain.BackgroundModeTile:    {"--bg-tile"},
		domain.BackgroundModeSpan:    {"--no-xinerama", "--bg-fill"},
	}
	for mode, wantFlags := range modes {
		runner.calls = nil
		if _, err := b.SetBackground(domain.BackgroundSetOptions{
			Path: "/tmp/wall.png",
			Mode: mode,
			Save: true,
		}); err != nil {
			t.Fatalf("SetBackground(%s) failed: %v", mode, err)
		}
		want := append(append([]string{}, wantFlags...), "/tmp/wall.png")
		if len(runner.calls) != 1 || runner.calls[0].name != "feh" || !slices.Equal(runner.calls[0].args, want) {
			t.Errorf("mode %s calls = %+v, want feh %v", mode, runner.calls, want)
		}
	}

	// --no-save passes --no-fehbg and --bg-color passes --image-bg.
	runner.calls = nil
	if _, err := b.SetBackground(domain.BackgroundSetOptions{
		Path:  "/tmp/wall.png",
		Mode:  domain.BackgroundModeFit,
		Color: "#112233",
		Save:  false,
	}); err != nil {
		t.Fatalf("SetBackground no-save failed: %v", err)
	}
	wantNoSave := []string{"--bg-max", "--image-bg", "#112233", "--no-fehbg", "/tmp/wall.png"}
	if len(runner.calls) != 1 || !slices.Equal(runner.calls[0].args, wantNoSave) {
		t.Errorf("no-save args = %+v, want %v", runner.calls, wantNoSave)
	}

	// Reject per-output.
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/wall.png", Output: "DP-1"}); err == nil {
		t.Error("expected error for per-output with feh")
	}

	// Solid color uses xsetroot.
	runner.calls = nil
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Color: "#1e1e2e", Save: true}); err != nil {
		t.Fatalf("solid color failed: %v", err)
	}
	if len(runner.calls) != 1 || runner.calls[0].name != "xsetroot" || !slices.Equal(runner.calls[0].args, []string{"-solid", "#1e1e2e"}) {
		t.Errorf("solid color calls = %+v", runner.calls)
	}

	// Get falls back to state file when ~/.fehbg is absent.
	st, err := b.GetBackground()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Entries) != 1 || st.Entries[0].Color != "#1e1e2e" {
		t.Errorf("expected state file fallback, got %+v", st)
	}

	// Get prefers ~/.fehbg when present.
	fehbgPath := filepath.Join(home, ".fehbg")
	if err := os.WriteFile(fehbgPath, []byte("#!/bin/sh\nfeh --no-fehbg --bg-center '/tmp/saved.png'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err = b.GetBackground()
	if err != nil {
		t.Fatal(err)
	}
	if st.Source != fehbgPath || len(st.Entries) != 1 || st.Entries[0].Path != "/tmp/saved.png" || st.Entries[0].Mode != domain.BackgroundModeCenter {
		t.Errorf("unexpected GetBackground from .fehbg: %+v", st)
	}
}

func TestXwallpaperBackend(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	state := t.TempDir()
	getenv, homeFn := makeEnv(home, state, nil)

	f := XwallpaperFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, getenv, homeFn)
	if res := f.Probe(); res.OK || !strings.Contains(res.Reason, "not found in PATH") {
		t.Errorf("expected PATH probe failure, got %+v", res)
	}

	runner := &fakeRunner{bins: map[string]bool{"xwallpaper": true, "xsetroot": true}}
	f = XwallpaperFactoryWithEnv(runner, getenv, homeFn)
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected OK probe, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}

	// Span mode rejected.
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/w.png", Mode: domain.BackgroundModeSpan}); err == nil {
		t.Error("expected span mode error")
	}

	// Multi-output save and get.
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/a.png", Mode: domain.BackgroundModeFill, Output: "DP-1", Save: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/b.png", Mode: domain.BackgroundModeFit, Output: "HDMI-1", Save: true}); err != nil {
		t.Fatal(err)
	}

	st, err := b.GetBackground()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %+v", st.Entries)
	}
}

func TestGsettingsBackend(t *testing.T) {
	t.Parallel()
	// Non-GNOME session without gsettings must not ask for an install.
	nonGNOME := func(k string) string {
		if k == "DISPLAY" {
			return ":99"
		}
		return ""
	}
	f := GsettingsFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, nonGNOME)
	if res := f.Probe(); res.OK || res.Kind != registry.KindNotApplicable {
		t.Errorf("expected not-applicable before PATH check, got %+v", res)
	}

	gnomeNoTool := func(k string) string {
		if k == "XDG_CURRENT_DESKTOP" {
			return "GNOME"
		}
		return ""
	}
	f = GsettingsFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, gnomeNoTool)
	if res := f.Probe(); res.OK || res.Kind != registry.KindMissing || res.Tool != "gsettings" {
		t.Errorf("expected missing gsettings, got %+v", res)
	}

	gnomeEnv := func(k string) string {
		if k == "XDG_CURRENT_DESKTOP" {
			return "ubuntu:GNOME"
		}
		return ""
	}
	runner := &fakeRunner{
		bins: map[string]bool{"gsettings": true},
		handler: func(name string, args ...string) (string, error) {
			if name == "gsettings" && slices.Equal(args, []string{"list-schemas"}) {
				return "org.gnome.desktop.background\norg.gnome.desktop.interface\n", nil
			}
			if len(args) == 3 && args[0] == "get" {
				switch args[2] {
				case "picture-uri":
					return "'file:///home/user/my%20wall.png'\n", nil
				case "picture-options":
					return "'zoom'\n", nil
				case "primary-color":
					return "'#1e1e2e'\n", nil
				}
			}
			return "", nil
		},
	}
	f = GsettingsFactoryWithEnv(runner, gnomeEnv)
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected OK probe, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}

	st, err := b.GetBackground()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Entries) != 1 || st.Entries[0].Path != "/home/user/my wall.png" || st.Entries[0].Mode != domain.BackgroundModeFill || st.Entries[0].Color != "#1e1e2e" {
		t.Errorf("unexpected GetBackground: %+v", st)
	}

	runner.calls = nil
	if _, err := b.SetBackground(domain.BackgroundSetOptions{
		Path:  "/tmp/test wall.png",
		Mode:  domain.BackgroundModeFit,
		Color: "#000000",
	}); err != nil {
		t.Fatalf("SetBackground failed: %v", err)
	}
	if len(runner.calls) != 4 {
		t.Fatalf("expected 4 gsettings calls, got %+v", runner.calls)
	}
	if !slices.Equal(runner.calls[0].args, []string{"set", gnomeBackgroundSchema, "picture-uri", "file:///tmp/test%20wall.png"}) {
		t.Errorf("call 0 = %+v", runner.calls[0])
	}
	if !slices.Equal(runner.calls[2].args, []string{"set", gnomeBackgroundSchema, "picture-options", "scaled"}) {
		t.Errorf("call 2 = %+v", runner.calls[2])
	}
}
