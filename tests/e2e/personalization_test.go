//go:build e2e

package e2e

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func writeTestPNG(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 30, G: 30, B: 46, A: 255})
		}
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func runGsettings(t *testing.T, env []testkit.EnvOption, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "gsettings", args...)
	fullEnv := os.Environ()
	for _, opt := range env {
		fullEnv = opt(fullEnv)
	}
	cmd.Env = fullEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gsettings %v failed: %v\noutput: %s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func createCursorTheme(t *testing.T, iconsDir, name, displayName, comment string) {
	t.Helper()
	themeDir := filepath.Join(iconsDir, name)
	if err := os.MkdirAll(filepath.Join(themeDir, "cursors"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := "[Icon Theme]\nName=" + displayName + "\nComment=" + comment + "\n"
	if err := os.WriteFile(filepath.Join(themeDir, "index.theme"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalizationBackgroundFehE2E(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &xvfbRootMu)
	requireX11Display(t)
	requireTool(t, "feh")
	requireTool(t, "xsetroot")

	wall := writeTestPNG(t, "my wall.png")
	altWall := writeTestPNG(t, "alt wall.png")
	home := t.TempDir()
	_, base := testkit.IsolatedConfigOpts(t)
	// Under Wayland, drive Xwayland as a plain X server: feh rejects Wayland sessions.
	env := testkit.ExtendEnv(base, testkit.WithEnv("HOME", home), testkit.WithoutEnv("WAYLAND_DISPLAY"))

	// set --mode fill creates ~/.fehbg, get reads it back.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "set", wall, "--mode", "fill"}, env...)
	fehbgPath := filepath.Join(home, ".fehbg")
	fehbgBefore, err := os.ReadFile(fehbgPath)
	if err != nil {
		t.Fatalf("expected ~/.fehbg to exist: %v", err)
	}
	got := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "get"}, env...).Stdout)
	if got.Backend != "feh" || len(got.Entries) != 1 || got.Entries[0].Path != wall || got.Entries[0].Mode != domain.BackgroundModeFill {
		t.Fatalf("unexpected feh background state: %+v", got)
	}

	// --no-save leaves ~/.fehbg unchanged.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "set", altWall, "--mode", "fit", "--bg-color", "#1e1e2e", "--no-save"}, env...)
	fehbgAfterNoSave, err := os.ReadFile(fehbgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(fehbgAfterNoSave) != string(fehbgBefore) {
		t.Errorf("--no-save modified ~/.fehbg:\nbefore: %s\nafter:  %s", string(fehbgBefore), string(fehbgAfterNoSave))
	}

	// --dry-run does not modify saved state.
	dryRes := testkit.MustJSON[struct {
		DryRun  bool                     `json:"dry_run"`
		Entries []domain.BackgroundEntry `json:"entries"`
	}](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "set", altWall, "--mode", "center", "--dry-run"}, env...).Stdout)
	if !dryRes.DryRun || len(dryRes.Entries) != 1 || dryRes.Entries[0].Path != altWall {
		t.Errorf("unexpected feh dry-run result: %+v", dryRes)
	}
	fehbgAfterDry, err := os.ReadFile(fehbgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(fehbgAfterDry) != string(fehbgBefore) {
		t.Errorf("--dry-run modified ~/.fehbg:\nbefore: %s\nafter:  %s", string(fehbgBefore), string(fehbgAfterDry))
	}

	// Solid color via real xsetroot -solid + state-file fallback when ~/.fehbg is absent.
	if err := os.Remove(fehbgPath); err != nil {
		t.Fatal(err)
	}
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "set", "--bg-color", "#223344"}, env...)
	solid := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "get"}, env...).Stdout)
	if solid.Backend != "feh" || len(solid.Entries) != 1 || solid.Entries[0].Color != "#223344" || solid.Entries[0].Path != "" {
		t.Fatalf("unexpected feh solid color state: %+v", solid)
	}
}

func TestPersonalizationBackgroundXwallpaperE2E(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockShared(t, &xvfbDisplayMu)
	lockResource(t, &xvfbRootMu)
	requireX11Session(t)
	requireTool(t, "xwallpaper")
	requireTool(t, "xsetroot")

	wall := writeTestPNG(t, "xw wall.png")
	altWall := writeTestPNG(t, "xw alt.png")
	home := t.TempDir()
	_, base := testkit.IsolatedConfigOpts(t)
	env := testkit.ExtendEnv(base, testkit.WithEnv("HOME", home))

	// Discover a live connected output on Xvfb.
	monitors := testkit.MustJSON[[]domain.DisplayOutput](t, testkit.MustRunConf(t, []string{"--json", "display", "monitor", "list"}, env...).Stdout)
	var liveOutput string
	for _, m := range monitors {
		if m.Connected {
			liveOutput = m.Name
			break
		}
	}
	if liveOutput == "" {
		t.Fatal("no connected monitor found on Xvfb")
	}

	// set --mode fit and get.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", wall, "--mode", "fit"}, env...)
	got := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "get"}, env...).Stdout)
	if got.Backend != "xwallpaper" || len(got.Entries) != 1 || got.Entries[0].Path != wall || got.Entries[0].Mode != domain.BackgroundModeFit {
		t.Fatalf("unexpected xwallpaper background state: %+v", got)
	}

	// Per-output set and get.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", altWall, "--output", liveOutput, "--mode", "center"}, env...)
	gotOut := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "get"}, env...).Stdout)
	foundOutput := false
	for _, e := range gotOut.Entries {
		if e.Output == liveOutput && e.Path == altWall && e.Mode == domain.BackgroundModeCenter {
			foundOutput = true
		}
	}
	if !foundOutput {
		t.Fatalf("expected output %q entry in xwallpaper state: %+v", liveOutput, gotOut)
	}

	// --dry-run does not overwrite saved state.
	dryRes := testkit.MustJSON[struct {
		DryRun bool `json:"dry_run"`
	}](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", wall, "--mode", "tile", "--dry-run"}, env...).Stdout)
	if !dryRes.DryRun {
		t.Fatalf("expected dry_run=true")
	}
	afterDry := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "get"}, env...).Stdout)
	if len(afterDry.Entries) != len(gotOut.Entries) {
		t.Errorf("--dry-run altered xwallpaper saved state: before=%+v after=%+v", gotOut, afterDry)
	}

	// Solid color via real xsetroot -solid + get.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", "--bg-color", "#112233"}, env...)
	solid := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "get"}, env...).Stdout)
	if len(solid.Entries) != 1 || solid.Entries[0].Color != "#112233" || solid.Entries[0].Path != "" {
		t.Fatalf("unexpected xwallpaper solid color state: %+v", solid)
	}

	// Unsupported span mode fails cleanly with exit 1.
	spanRes := testkit.RunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", wall, "--mode", "span"}, env...)
	testkit.AssertCleanJSONError(t, spanRes, 1, "span")
}

func TestPersonalizationBackgroundGsettingsE2E(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	requireTool(t, "gsettings")

	wall := writeTestPNG(t, "my wall.png")
	home := t.TempDir()
	_, base := testkit.IsolatedConfigOpts(t)
	env := testkit.ExtendEnv(base,
		testkit.WithEnv("HOME", home),
		testkit.WithEnv("XDG_CURRENT_DESKTOP", "GNOME"),
		testkit.WithEnv("GSETTINGS_BACKEND", "keyfile"),
	)

	// Doctor auto-selects gsettings for background in a GNOME session.
	if got := testkit.SelectedBackend(t, "background", env...); got != "gsettings" {
		t.Fatalf("expected background auto-selected backend gsettings, got %q", got)
	}

	// Set image with spaces + fit mode + bg-color.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "set", wall, "--mode", "fit", "--bg-color", "#1e1e2e"}, env...)
	got := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "get"}, env...).Stdout)
	if got.Backend != "gsettings" || len(got.Entries) != 1 || got.Entries[0].Path != wall || got.Entries[0].Mode != domain.BackgroundModeFit || got.Entries[0].Color != "#1e1e2e" {
		t.Fatalf("unexpected gsettings background state: %+v", got)
	}
	if rawURI := runGsettings(t, env, "get", "org.gnome.desktop.background", "picture-uri"); !strings.Contains(rawURI, "my%20wall.png") {
		t.Errorf("unexpected gsettings picture-uri: %s", rawURI)
	}
	if rawOpt := runGsettings(t, env, "get", "org.gnome.desktop.background", "picture-options"); rawOpt != "'scaled'" {
		t.Errorf("unexpected gsettings picture-options: %s, want 'scaled'", rawOpt)
	}

	// Exercise remaining mode mappings against real gsettings schema validation.
	modeChecks := map[domain.BackgroundMode]string{
		domain.BackgroundModeFill:    "'zoom'",
		domain.BackgroundModeStretch: "'stretched'",
		domain.BackgroundModeCenter:  "'centered'",
		domain.BackgroundModeTile:    "'wallpaper'",
		domain.BackgroundModeSpan:    "'spanned'",
	}
	for mode, wantOpt := range modeChecks {
		testkit.MustRunConf(t, []string{"--json", "personalization", "background", "set", wall, "--mode", string(mode)}, env...)
		if rawOpt := runGsettings(t, env, "get", "org.gnome.desktop.background", "picture-options"); rawOpt != wantOpt {
			t.Errorf("mode %s -> picture-options=%s, want %s", mode, rawOpt, wantOpt)
		}
	}

	// Solid color only.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "set", "--bg-color", "#334455"}, env...)
	solid := testkit.MustJSON[domain.BackgroundState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "background", "get"}, env...).Stdout)
	if len(solid.Entries) != 1 || solid.Entries[0].Path != "" || solid.Entries[0].Color != "#334455" {
		t.Fatalf("unexpected gsettings solid color state: %+v", solid)
	}
	if rawOpt := runGsettings(t, env, "get", "org.gnome.desktop.background", "picture-options"); rawOpt != "'none'" {
		t.Errorf("solid color picture-options=%s, want 'none'", rawOpt)
	}

	// --dry-run does not mutate real gsettings state.
	testkit.MustRunConf(t, []string{"--json", "personalization", "background", "set", "--bg-color", "#ff0000", "--dry-run"}, env...)
	if rawColor := runGsettings(t, env, "get", "org.gnome.desktop.background", "primary-color"); rawColor != "'#334455'" {
		t.Errorf("--dry-run modified primary-color to %s, want '#334455'", rawColor)
	}

	// Per-output is unsupported and exits 1.
	outRes := testkit.RunConf(t, []string{"--json", "personalization", "background", "set", wall, "--output", "DP-1"}, env...)
	testkit.AssertCleanJSONError(t, outRes, 1, "per-output")
}

func TestPersonalizationCursorXcursorE2E(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &xvfbRootMu)
	requireX11Display(t)
	requireTool(t, "xrdb")
	requireTool(t, "xsetroot")

	origXRDB, _ := exec.CommandContext(t.Context(), "xrdb", "-query").Output()
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if len(strings.TrimSpace(string(origXRDB))) > 0 {
			cmd := exec.CommandContext(ctx, "xrdb", "-load")
			cmd.Stdin = strings.NewReader(string(origXRDB))
			_ = cmd.Run()
		} else {
			_ = exec.CommandContext(ctx, "xrdb", "-remove").Run()
		}
	})

	home := t.TempDir()
	dataHome := t.TempDir()
	iconsDir := filepath.Join(dataHome, "icons")
	createCursorTheme(t, iconsDir, "E2E-Cursor", "E2E Cursor", "Primary test theme")
	createCursorTheme(t, iconsDir, "Alt-Cursor", "Alt Cursor", "Alternate test theme")
	createCursorTheme(t, iconsDir, "default", "Default", "Must be skipped")

	xdg, base := testkit.IsolatedConfigOpts(t)
	env := testkit.ExtendEnv(base,
		testkit.WithEnv("HOME", home),
		testkit.WithEnv("XDG_DATA_HOME", dataHome),
		testkit.WithEnv("XDG_DATA_DIRS", t.TempDir()),
	)

	// List skips "default" and supports query filtering.
	themes := testkit.MustJSON[[]domain.CursorTheme](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "list"}, env...).Stdout)
	if len(themes) != 2 {
		t.Fatalf("expected 2 cursor themes (excluding default), got %+v", themes)
	}
	filtered := testkit.MustJSON[[]domain.CursorTheme](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "list", "alt"}, env...).Stdout)
	if len(filtered) != 1 || filtered[0].Name != "Alt-Cursor" {
		t.Fatalf("unexpected filtered cursor themes: %+v", filtered)
	}

	// --dry-run does not create target files.
	xrPath := filepath.Join(home, ".Xresources")
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "E2E-Cursor", "--size", "32", "--dry-run"}, env...)
	if _, err := os.Stat(xrPath); err == nil {
		t.Fatalf("--dry-run created %s", xrPath)
	}

	// Set theme + size writes all 4 files and loads into real xrdb on Xvfb.
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "E2E-Cursor", "--size", "32"}, env...)
	st := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "get"}, env...).Stdout)
	if !st.Consistent || st.Theme != "E2E-Cursor" || st.Size != 32 {
		t.Fatalf("unexpected cursor state: %+v", st)
	}
	for path, wants := range map[string][]string{
		xrPath: {"Xcursor.theme: E2E-Cursor", "Xcursor.size: 32"},
		filepath.Join(home, ".icons", "default", "index.theme"): {"Inherits=E2E-Cursor"},
		filepath.Join(xdg, "gtk-3.0", "settings.ini"):           {"gtk-cursor-theme-name=E2E-Cursor", "gtk-cursor-theme-size=32"},
		filepath.Join(xdg, "gtk-4.0", "settings.ini"):           {"gtk-cursor-theme-name=E2E-Cursor", "gtk-cursor-theme-size=32"},
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, want := range wants {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s missing %q:\n%s", path, want, string(raw))
			}
		}
	}
	xrdbOut := testkit.MustRunTool(t, "xrdb", "-query")
	if !strings.Contains(xrdbOut, "Xcursor.theme:\tE2E-Cursor") && !strings.Contains(xrdbOut, "Xcursor.theme: E2E-Cursor") {
		t.Errorf("xrdb -query missing Xcursor.theme=E2E-Cursor:\n%s", xrdbOut)
	}
	if !strings.Contains(xrdbOut, "Xcursor.size:\t32") && !strings.Contains(xrdbOut, "Xcursor.size: 32") {
		t.Errorf("xrdb -query missing Xcursor.size=32:\n%s", xrdbOut)
	}

	// Set --size only preserves current theme.
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "--size", "48"}, env...)
	st48 := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "get"}, env...).Stdout)
	if !st48.Consistent || st48.Theme != "E2E-Cursor" || st48.Size != 48 {
		t.Fatalf("expected theme preserved at size 48, got %+v", st48)
	}

	// Drift detection and reconciliation.
	gtk3Path := filepath.Join(xdg, "gtk-3.0", "settings.ini")
	if err := os.WriteFile(gtk3Path, []byte("[Settings]\ngtk-cursor-theme-name=Alt-Cursor\ngtk-cursor-theme-size=48\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	drifted := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "get"}, env...).Stdout)
	if drifted.Consistent || len(drifted.Warnings) == 0 {
		t.Fatalf("expected drift detected with warning, got %+v", drifted)
	}
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "E2E-Cursor"}, env...)
	reconciled := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "get"}, env...).Stdout)
	if !reconciled.Consistent || reconciled.Theme != "E2E-Cursor" {
		t.Fatalf("expected reconciled consistent state, got %+v", reconciled)
	}

	// Unknown theme fails without --force and succeeds with --force.
	missingRes := testkit.RunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "DoesNotExist"}, env...)
	testkit.AssertCleanJSONError(t, missingRes, 1, "not found")
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "DoesNotExist", "--force"}, env...)
}

func TestPersonalizationCursorGsettingsE2E(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	requireTool(t, "gsettings")

	home := t.TempDir()
	dataHome := t.TempDir()
	createCursorTheme(t, filepath.Join(dataHome, "icons"), "E2E-GNOME-Cursor", "E2E GNOME Cursor", "GNOME test theme")

	_, base := testkit.IsolatedConfigOpts(t)
	env := testkit.ExtendEnv(base,
		testkit.WithEnv("HOME", home),
		testkit.WithEnv("XDG_DATA_HOME", dataHome),
		testkit.WithEnv("XDG_CURRENT_DESKTOP", "GNOME"),
		testkit.WithEnv("GSETTINGS_BACKEND", "keyfile"),
	)

	// Doctor auto-selects gsettings for cursor in a GNOME session.
	if got := testkit.SelectedBackend(t, "cursor", env...); got != "gsettings" {
		t.Fatalf("expected cursor auto-selected backend gsettings, got %q", got)
	}

	// List discovers installed theme.
	themes := testkit.MustJSON[[]domain.CursorTheme](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "list"}, env...).Stdout)
	foundTheme := false
	for _, th := range themes {
		if th.Name == "E2E-GNOME-Cursor" {
			foundTheme = true
			break
		}
	}
	if !foundTheme {
		t.Fatalf("expected E2E-GNOME-Cursor in cursor themes: %+v", themes)
	}

	// Set theme + size and verify directly via real gsettings.
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "set", "E2E-GNOME-Cursor", "--size", "32"}, env...)
	st := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "get"}, env...).Stdout)
	if st.Backend != "gsettings" || !st.Consistent || st.Theme != "E2E-GNOME-Cursor" || st.Size != 32 {
		t.Fatalf("unexpected gsettings cursor state: %+v", st)
	}
	if rawTheme := runGsettings(t, env, "get", "org.gnome.desktop.interface", "cursor-theme"); rawTheme != "'E2E-GNOME-Cursor'" {
		t.Errorf("gsettings cursor-theme=%s, want 'E2E-GNOME-Cursor'", rawTheme)
	}
	if rawSize := runGsettings(t, env, "get", "org.gnome.desktop.interface", "cursor-size"); rawSize != "32" {
		t.Errorf("gsettings cursor-size=%s, want 32", rawSize)
	}

	// Set --size only preserves theme.
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "set", "--size", "48"}, env...)
	if rawTheme := runGsettings(t, env, "get", "org.gnome.desktop.interface", "cursor-theme"); rawTheme != "'E2E-GNOME-Cursor'" {
		t.Errorf("expected cursor-theme preserved, got %s", rawTheme)
	}
	if rawSize := runGsettings(t, env, "get", "org.gnome.desktop.interface", "cursor-size"); rawSize != "48" {
		t.Errorf("gsettings cursor-size=%s, want 48", rawSize)
	}

	// --dry-run does not mutate real gsettings state.
	testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "set", "--size", "64", "--dry-run"}, env...)
	if rawSize := runGsettings(t, env, "get", "org.gnome.desktop.interface", "cursor-size"); rawSize != "48" {
		t.Errorf("--dry-run modified cursor-size to %s, want 48", rawSize)
	}
}
