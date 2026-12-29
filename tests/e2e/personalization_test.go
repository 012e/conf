//go:build e2e

package e2e

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
)

func writeTestPNG(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test-wall.png")
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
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

func TestPersonalizationBackgroundE2E(t *testing.T) {
	requireEnv(t, "DISPLAY")
	requireTool(t, "feh")
	requireTool(t, "xwallpaper")

	wall := writeTestPNG(t)
	home := t.TempDir()
	_, base := isolatedConfigOpts(t)
	env := append(append([]envOption(nil), base...), withEnv("HOME", home))

	// feh set, get, restore.
	mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "set", wall, "--mode", "fill"}, env...)
	gotFeh := mustJSON[domain.BackgroundState](t, mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "get"}, env...).Stdout)
	if gotFeh.Backend != "feh" || len(gotFeh.Entries) != 1 || gotFeh.Entries[0].Path != wall {
		t.Fatalf("unexpected feh background state: %+v", gotFeh)
	}
	mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "feh", "restore"}, env...)

	// xwallpaper set, get, restore.
	mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "set", wall, "--mode", "fit"}, env...)
	gotXW := mustJSON[domain.BackgroundState](t, mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "get"}, env...).Stdout)
	if gotXW.Backend != "xwallpaper" || len(gotXW.Entries) != 1 || gotXW.Entries[0].Path != wall || gotXW.Entries[0].Mode != domain.BackgroundModeFit {
		t.Fatalf("unexpected xwallpaper background state: %+v", gotXW)
	}
	mustRunConf(t, []string{"--json", "personalization", "background", "--backend", "xwallpaper", "restore"}, env...)
}

func TestPersonalizationCursorE2E(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	themeDir := filepath.Join(dataHome, "icons", "E2E-Cursor")
	if err := os.MkdirAll(filepath.Join(themeDir, "cursors"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "index.theme"), []byte("[Icon Theme]\nName=E2E Cursor\nComment=Test theme\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	xdg, base := isolatedConfigOpts(t)
	env := append(append([]envOption(nil), base...),
		withEnv("HOME", home),
		withEnv("XDG_DATA_HOME", dataHome),
		withEnv("XDG_DATA_DIRS", t.TempDir()),
	)

	// List includes E2E-Cursor.
	themes := mustJSON[[]domain.CursorTheme](t, mustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "list"}, env...).Stdout)
	if len(themes) != 1 || themes[0].Name != "E2E-Cursor" {
		t.Fatalf("unexpected cursor themes: %+v", themes)
	}

	// Set theme + size.
	mustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "set", "E2E-Cursor", "--size", "32"}, env...)

	// Verify Get reports consistent state.
	st := mustJSON[domain.CursorState](t, mustRunConf(t, []string{"--json", "personalization", "cursor", "--backend", "xcursor", "get"}, env...).Stdout)
	if !st.Consistent || st.Theme != "E2E-Cursor" || st.Size != 32 {
		t.Fatalf("unexpected cursor state: %+v", st)
	}

	// Verify GTK3 settings file written under isolated XDG_CONFIG_HOME.
	gtk3, err := os.ReadFile(filepath.Join(xdg, "gtk-3.0", "settings.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gtk3), "gtk-cursor-theme-name=E2E-Cursor") || !strings.Contains(string(gtk3), "gtk-cursor-theme-size=32") {
		t.Errorf("unexpected gtk-3.0/settings.ini:\n%s", string(gtk3))
	}
}
