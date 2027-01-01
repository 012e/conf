package cursor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/execx"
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

func setupCursorEnv(t *testing.T) (home, cfgHome, dataHome string, getenv func(string) string, homeFn func() (string, error)) {
	t.Helper()
	home = t.TempDir()
	cfgHome = t.TempDir()
	dataHome = t.TempDir()
	dataDir := t.TempDir()
	m := map[string]string{
		"DISPLAY":         ":0",
		"XDG_CONFIG_HOME": cfgHome,
		"XDG_DATA_HOME":   dataHome,
		"XDG_DATA_DIRS":   dataDir,
	}
	return home, cfgHome, dataHome, func(k string) string { return m[k] }, func() (string, error) { return home, nil }
}

func createTheme(t *testing.T, iconsDir, name, displayName, comment string) {
	t.Helper()
	dir := filepath.Join(iconsDir, name)
	if err := os.MkdirAll(filepath.Join(dir, "cursors"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := "[Icon Theme]\nName=" + displayName + "\nComment=" + comment + "\n"
	if err := os.WriteFile(filepath.Join(dir, "index.theme"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestXcursorGetSetDriftAndPreserve(t *testing.T) {
	t.Parallel()
	home, cfgHome, dataHome, getenv, homeFn := setupCursorEnv(t)
	runner := &fakeRunner{bins: map[string]bool{"xrdb": true, "xsetroot": true}}

	// Seed installed themes (including "default" which must be skipped).
	createTheme(t, filepath.Join(dataHome, "icons"), "Bibata-Modern-Classic", "Bibata Modern Classic", "Material cursor")
	createTheme(t, filepath.Join(home, ".icons"), "Adwaita", "Adwaita", "Default GNOME cursor")
	createTheme(t, filepath.Join(home, ".icons"), "default", "Default", "Alias dir")

	// Seed existing files with unrelated settings/comments and drifting themes.
	xrPath := filepath.Join(home, ".Xresources")
	if err := os.WriteFile(xrPath, []byte("! comment\nXft.dpi: 96\nXcursor.theme: OldTheme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gtk3Dir := filepath.Join(cfgHome, "gtk-3.0")
	if err := os.MkdirAll(gtk3Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gtk3Path := filepath.Join(gtk3Dir, "settings.ini")
	if err := os.WriteFile(gtk3Path, []byte("[Settings]\ngtk-theme-name=Adwaita-dark\ngtk-cursor-theme-name=OtherTheme\ngtk-cursor-theme-size=16\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f := XcursorFactoryWithEnv(runner, getenv, homeFn)
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected OK probe, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}

	// Drift detected on GetCursor.
	st, err := b.GetCursor()
	if err != nil {
		t.Fatal(err)
	}
	if st.Consistent {
		t.Errorf("expected Consistent=false on drifting files, got %+v", st)
	}
	if st.Theme != "OldTheme" || st.Size != 16 {
		t.Errorf("unexpected canonical cursor state: %+v", st)
	}
	if len(st.Warnings) == 0 {
		t.Error("expected drift warning")
	}

	// Dry-run does not modify files or invoke commands.
	dry, err := b.SetCursor(domain.CursorSetOptions{Theme: "Bibata-Modern-Classic", Size: 32, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dry.Theme != "Bibata-Modern-Classic" || dry.Size != 32 || !dry.Consistent {
		t.Errorf("unexpected dry-run state: %+v", dry)
	}
	if len(runner.calls) != 0 {
		t.Errorf("expected no calls during dry-run, got %+v", runner.calls)
	}
	xrAfterDry, _ := os.ReadFile(xrPath)
	if !strings.Contains(string(xrAfterDry), "OldTheme") {
		t.Errorf("dry-run modified .Xresources: %s", string(xrAfterDry))
	}

	// Real SetCursor writes all 4 files, preserves unrelated entries, and refreshes X11.
	updated, err := b.SetCursor(domain.CursorSetOptions{Theme: "Bibata-Modern-Classic", Size: 24})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Consistent || updated.Theme != "Bibata-Modern-Classic" || updated.Size != 24 {
		t.Errorf("unexpected updated state: %+v", updated)
	}
	if len(runner.calls) != 2 || runner.calls[0].name != "xrdb" || runner.calls[1].name != "xsetroot" {
		t.Errorf("expected xrdb and xsetroot calls, got %+v", runner.calls)
	}

	xrData, _ := os.ReadFile(xrPath)
	for _, want := range []string{"! comment", "Xft.dpi: 96", "Xcursor.theme: Bibata-Modern-Classic", "Xcursor.size: 24"} {
		if !strings.Contains(string(xrData), want) {
			t.Errorf(".Xresources missing %q:\n%s", want, string(xrData))
		}
	}
	gtk3Data, _ := os.ReadFile(gtk3Path)
	for _, want := range []string{"gtk-theme-name=Adwaita-dark", "gtk-cursor-theme-name=Bibata-Modern-Classic", "gtk-cursor-theme-size=24"} {
		if !strings.Contains(string(gtk3Data), want) {
			t.Errorf("gtk3 settings.ini missing %q:\n%s", want, string(gtk3Data))
		}
	}
	iconsData, _ := os.ReadFile(filepath.Join(home, ".icons", "default", "index.theme"))
	if !strings.Contains(string(iconsData), "Inherits=Bibata-Modern-Classic") {
		t.Errorf("icons/default/index.theme unexpected:\n%s", string(iconsData))
	}

	// Verify GetCursor is now consistent.
	after, err := b.GetCursor()
	if err != nil {
		t.Fatal(err)
	}
	if !after.Consistent || after.Theme != "Bibata-Modern-Classic" || after.Size != 24 {
		t.Errorf("expected consistent state after set, got %+v", after)
	}

	// ListCursorThemes skips "default" and marks active theme.
	themes, err := b.(domain.CursorThemeCatalog).ListCursorThemes()
	if err != nil {
		t.Fatal(err)
	}
	if len(themes) != 2 {
		t.Fatalf("expected 2 themes, got %+v", themes)
	}
	if themes[0].Name != "Adwaita" || themes[0].Active {
		t.Errorf("unexpected theme 0: %+v", themes[0])
	}
	if themes[1].Name != "Bibata-Modern-Classic" || !themes[1].Active {
		t.Errorf("unexpected theme 1: %+v", themes[1])
	}
}

func TestDesktopSelection(t *testing.T) {
	t.Parallel()
	_, _, _, base, homeFn := setupCursorEnv(t)
	runner := &fakeRunner{bins: map[string]bool{"gsettings": true}}

	for _, tc := range []struct {
		desktop string
		factory func(execx.Runner, func(string) string, func() (string, error)) registry.Factory[domain.Cursor]
		ok      bool
	}{
		{"KDE", XcursorFactoryWithEnv, false},
		{"XFCE", XcursorFactoryWithEnv, true},
		{"X-Cinnamon", GsettingsFactoryWithEnv, false},
		{"Cinnamon", GsettingsFactoryWithEnv, false},
	} {
		getenv := func(k string) string {
			if k == "XDG_CURRENT_DESKTOP" {
				return tc.desktop
			}
			return base(k)
		}
		res := tc.factory(runner, getenv, homeFn).Probe()
		if res.OK != tc.ok || (!tc.ok && res.Kind != registry.KindNotApplicable) {
			t.Errorf("%s: probe = %+v, want ok=%v", tc.desktop, res, tc.ok)
		}
	}
}

func TestGsettingsCursorBackend(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	homeFn := func() (string, error) { return home, nil }

	// Non-GNOME session without gsettings must not ask for an install.
	f := GsettingsFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, func(k string) string {
		if k == "DISPLAY" {
			return ":99"
		}
		return ""
	}, homeFn)
	if res := f.Probe(); res.OK || res.Kind != registry.KindNotApplicable {
		t.Errorf("expected not-applicable before PATH check, got %+v", res)
	}

	f = GsettingsFactoryWithEnv(&fakeRunner{bins: map[string]bool{}}, func(k string) string {
		if k == "XDG_CURRENT_DESKTOP" {
			return "GNOME"
		}
		return ""
	}, homeFn)
	if res := f.Probe(); res.OK || res.Kind != registry.KindMissing || res.Tool != "gsettings" {
		t.Errorf("expected missing gsettings, got %+v", res)
	}

	gnomeEnv := func(k string) string {
		if k == "XDG_CURRENT_DESKTOP" {
			return "GNOME"
		}
		return ""
	}
	runner := &fakeRunner{
		bins: map[string]bool{"gsettings": true},
		handler: func(name string, args ...string) (string, error) {
			if name == "gsettings" && slices.Equal(args, []string{"list-schemas"}) {
				return "org.gnome.desktop.interface\n", nil
			}
			if len(args) == 3 && args[0] == "get" {
				if args[2] == "cursor-theme" {
					return "'Adwaita'\n", nil
				}
				if args[2] == "cursor-size" {
					return "24\n", nil
				}
			}
			return "", nil
		},
	}
	f = GsettingsFactoryWithEnv(runner, gnomeEnv, homeFn)
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected OK probe, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}

	st, err := b.GetCursor()
	if err != nil {
		t.Fatal(err)
	}
	if st.Theme != "Adwaita" || st.Size != 24 || !st.Consistent {
		t.Errorf("unexpected GetCursor: %+v", st)
	}

	runner.calls = nil
	updated, err := b.SetCursor(domain.CursorSetOptions{Theme: "Bibata-Modern-Classic", Size: 32})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Theme != "Bibata-Modern-Classic" || updated.Size != 32 {
		t.Errorf("unexpected updated cursor: %+v", updated)
	}
	if len(runner.calls) != 4 { // 2 gets inside SetCursor + 2 sets
		t.Errorf("expected 4 gsettings calls, got %+v", runner.calls)
	}
}

func TestXcursorSetUsesXcfAndSyncsOptionalTargets(t *testing.T) {
	t.Parallel()
	home, cfgHome, dataHome, getenv, homeFn := setupCursorEnv(t)

	// Install Banana theme with a real cursors/left_ptr file in XDG_DATA_HOME/icons.
	createTheme(t, filepath.Join(dataHome, "icons"), "Banana", "Banana", "Banana cursor")
	leftPtr := filepath.Join(dataHome, "icons", "Banana", "cursors", "left_ptr")
	if err := os.WriteFile(leftPtr, []byte("xcursor"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed existing xsettingsd.conf and .gtkrc-2.0 with unrelated settings and old values.
	xsDir := filepath.Join(cfgHome, "xsettingsd")
	if err := os.MkdirAll(xsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	xsPath := filepath.Join(xsDir, "xsettingsd.conf")
	if err := os.WriteFile(xsPath, []byte("# comment\nNet/ThemeName \"Adwaita-dark\"\nGtk/CursorThemeName \"OldTheme\"\nGtk/CursorThemeSize 16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gtk2Path := filepath.Join(home, ".gtkrc-2.0")
	if err := os.WriteFile(gtk2Path, []byte("# gtk2 comment\ninclude \"/home/user/.gtkrc-2.0.mine\"\ngtk-theme-name=\"Adwaita-dark\"\ngtk-cursor-theme-name=\"OldTheme\"\ngtk-cursor-theme-size=16\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		bins: map[string]bool{"xrdb": true, "xsetroot": true, "pkill": true, "gsettings": true},
		handler: func(name string, args ...string) (string, error) {
			if name == "gsettings" && slices.Equal(args, []string{"list-schemas"}) {
				return "org.gnome.desktop.interface\n", nil
			}
			return "", nil
		},
	}

	b, err := XcursorFactoryWithEnv(runner, getenv, homeFn).New()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := b.SetCursor(domain.CursorSetOptions{Theme: "Banana", Size: 32}); err != nil {
		t.Fatal(err)
	}

	wantCall := func(name string, args ...string) bool {
		for _, c := range runner.calls {
			if c.name == name && slices.Equal(c.args, args) {
				return true
			}
		}
		return false
	}

	if !wantCall("xsetroot", "-xcf", leftPtr, "32") {
		t.Errorf("expected xsetroot -xcf %s 32, got %+v", leftPtr, runner.calls)
	}
	if !wantCall("pkill", "-HUP", "-x", "xsettingsd") {
		t.Errorf("expected pkill -HUP -x xsettingsd, got %+v", runner.calls)
	}
	if !wantCall("gsettings", "set", "org.gnome.desktop.interface", "cursor-theme", "Banana") {
		t.Errorf("expected gsettings cursor-theme Banana, got %+v", runner.calls)
	}
	if !wantCall("gsettings", "set", "org.gnome.desktop.interface", "cursor-size", "32") {
		t.Errorf("expected gsettings cursor-size 32, got %+v", runner.calls)
	}

	xsData, err := os.ReadFile(xsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# comment", "Net/ThemeName \"Adwaita-dark\"", "Gtk/CursorThemeName \"Banana\"", "Gtk/CursorThemeSize 32"} {
		if !strings.Contains(string(xsData), want) {
			t.Errorf("xsettingsd.conf missing %q:\n%s", want, string(xsData))
		}
	}

	gtk2Data, err := os.ReadFile(gtk2Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# gtk2 comment", "include \"/home/user/.gtkrc-2.0.mine\"", "gtk-theme-name=\"Adwaita-dark\"", "gtk-cursor-theme-name=\"Banana\"", "gtk-cursor-theme-size=32"} {
		if !strings.Contains(string(gtk2Data), want) {
			t.Errorf(".gtkrc-2.0 missing %q:\n%s", want, string(gtk2Data))
		}
	}
}

func TestXcursorSetXcfFallbackAndOptionalSkip(t *testing.T) {
	t.Parallel()
	home, cfgHome, dataHome, getenv, homeFn := setupCursorEnv(t)

	createTheme(t, filepath.Join(dataHome, "icons"), "Banana", "Banana", "Banana cursor")
	leftPtr := filepath.Join(dataHome, "icons", "Banana", "cursors", "left_ptr")
	if err := os.WriteFile(leftPtr, []byte("xcursor"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		bins: map[string]bool{"xrdb": true, "xsetroot": true, "pkill": true, "gsettings": true},
		handler: func(name string, args ...string) (string, error) {
			if name == "xsetroot" && len(args) > 0 && args[0] == "-xcf" {
				return "", errors.New("xcf failed")
			}
			if name == "gsettings" && slices.Equal(args, []string{"list-schemas"}) {
				return "org.gnome.desktop.interface\n", nil
			}
			if name == "gsettings" && len(args) > 0 && args[0] == "set" {
				return "", errors.New("no dconf")
			}
			return "", nil
		},
	}

	b, err := XcursorFactoryWithEnv(runner, getenv, homeFn).New()
	if err != nil {
		t.Fatal(err)
	}

	st, err := b.SetCursor(domain.CursorSetOptions{Theme: "Banana", Size: 24})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range st.Warnings {
		if strings.Contains(w, "xsetroot") || strings.Contains(w, "gsettings") {
			t.Errorf("unexpected warning: %q", w)
		}
	}

	sawFallback := false
	for _, c := range runner.calls {
		if c.name == "xsetroot" && slices.Equal(c.args, []string{"-cursor_name", "left_ptr"}) {
			sawFallback = true
		}
		if c.name == "pkill" {
			t.Errorf("expected pkill not to be called when no xsettingsd config exists, got %+v", runner.calls)
		}
	}
	if !sawFallback {
		t.Errorf("expected fallback xsetroot -cursor_name left_ptr, got %+v", runner.calls)
	}

	for _, absent := range []string{
		filepath.Join(cfgHome, "xsettingsd", "xsettingsd.conf"),
		filepath.Join(home, ".xsettingsd"),
		filepath.Join(home, ".gtkrc-2.0"),
	} {
		if _, err := os.Stat(absent); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected optional file %s not to be created", absent)
		}
	}
}
