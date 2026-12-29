package defaultapps

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"conf/internal/domain"
)

type testXDG struct {
	root       string
	home       string
	configHome string
	configDir  string
	dataHome   string
	dataDir    string
	desktop    string
}

func newTestXDG(t *testing.T) *testXDG {
	t.Helper()
	root := t.TempDir()
	return &testXDG{
		root:       root,
		home:       filepath.Join(root, "home"),
		configHome: filepath.Join(root, "config-home"),
		configDir:  filepath.Join(root, "config-sys"),
		dataHome:   filepath.Join(root, "data-home"),
		dataDir:    filepath.Join(root, "data-sys"),
	}
}

func (x *testXDG) env() xdgEnv {
	return xdgEnv{
		getenv: func(k string) string {
			switch k {
			case "XDG_CONFIG_HOME":
				return x.configHome
			case "XDG_CONFIG_DIRS":
				return x.configDir
			case "XDG_DATA_HOME":
				return x.dataHome
			case "XDG_DATA_DIRS":
				return x.dataDir
			case "XDG_CURRENT_DESKTOP":
				return x.desktop
			default:
				return ""
			}
		},
		userHomeDir: func() (string, error) {
			return x.home, nil
		},
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeDesktopEntry(t *testing.T, appDir, relPath, name, execCmd, mimeTypes string) string {
	t.Helper()
	p := filepath.Join(appDir, relPath)
	content := "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=" + execCmd + "\n"
	if mimeTypes != "" {
		content += "MimeType=" + mimeTypes + "\n"
	}
	writeTestFile(t, p, content)
	return p
}

func TestMimeappsProbe(t *testing.T) {
	t.Parallel()
	t.Run("ok when config home resolvable", func(t *testing.T) {
		t.Parallel()
		x := newTestXDG(t)
		f := mimeappsFactoryWithEnv(x.env())
		if f.Name != "mimeapps" || f.Priority != 100 {
			t.Fatalf("unexpected factory metadata: name=%q priority=%d", f.Name, f.Priority)
		}
		res := f.Probe()
		if !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
		wantPath := filepath.Join(x.configHome, "mimeapps.list")
		if !strings.Contains(res.Reason, wantPath) {
			t.Fatalf("expected Probe reason to include %q, got %q", wantPath, res.Reason)
		}
	})

	t.Run("fails when config home cannot be resolved", func(t *testing.T) {
		t.Parallel()
		env := xdgEnv{
			getenv: func(string) string { return "" },
			userHomeDir: func() (string, error) {
				return "", errors.New("no home")
			},
		}
		res := mimeappsFactoryWithEnv(env).Probe()
		if res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("fails when config home is a regular file", func(t *testing.T) {
		t.Parallel()
		x := newTestXDG(t)
		writeTestFile(t, x.configHome, "not a dir")
		res := mimeappsFactoryWithEnv(x.env()).Probe()
		if res.OK {
			t.Fatalf("expected Probe failure when XDG_CONFIG_HOME is a file, got %+v", res)
		}
	})
}

func TestXDGReadPrecedenceAndFallbacks(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)
	x.desktop = "ubuntu:GNOME"

	sysApps := filepath.Join(x.dataDir, "applications")
	writeDesktopEntry(t, sysApps, "de-cfg-home.desktop", "DE Config Home", "app1", "text/plain;")
	writeDesktopEntry(t, sysApps, "cfg-home.desktop", "Config Home", "app2", "text/plain;")
	writeDesktopEntry(t, sysApps, "de-cfg-sys.desktop", "DE Config Sys", "app3", "text/plain;")
	writeDesktopEntry(t, sysApps, "cfg-sys.desktop", "Config Sys", "app4", "text/plain;")
	writeDesktopEntry(t, sysApps, "data-home.desktop", "Data Home", "app5", "text/plain;")
	writeDesktopEntry(t, sysApps, "data-sys.desktop", "Data Sys", "app6", "text/plain;")
	writeDesktopEntry(t, sysApps, "cache-app.desktop", "Cache App", "app7", "application/x-cache-only;")
	writeDesktopEntry(t, sysApps, "a-desktop.desktop", "A Desktop", "app8", "application/x-desktop-only;")
	writeDesktopEntry(t, sysApps, "b-desktop.desktop", "B Desktop", "app9", "application/x-desktop-only;")

	// Populate all precedence layers with different apps for text/plain.
	writeTestFile(t, filepath.Join(x.dataDir, "applications", "mimeapps.list"),
		"[Default Applications]\ntext/plain=data-sys.desktop;\n")
	writeTestFile(t, filepath.Join(x.dataHome, "applications", "mimeapps.list"),
		"[Default Applications]\ntext/plain=data-home.desktop;\n")
	writeTestFile(t, filepath.Join(x.configDir, "mimeapps.list"),
		"[Default Applications]\ntext/plain=cfg-sys.desktop;\n")
	writeTestFile(t, filepath.Join(x.configDir, "gnome-mimeapps.list"),
		"[Default Applications]\ntext/plain=de-cfg-sys.desktop;\n")
	writeTestFile(t, filepath.Join(x.configHome, "mimeapps.list"),
		"[Default Applications]\ntext/plain=cfg-home.desktop;\n[Removed Associations]\napplication/x-desktop-only=a-desktop.desktop;\n")
	writeTestFile(t, filepath.Join(x.configHome, "gnome-mimeapps.list"),
		"[Default Applications]\ntext/plain=de-cfg-home.desktop;cfg-home.desktop;\n")
	writeTestFile(t, filepath.Join(sysApps, "mimeinfo.cache"),
		"[MIME Cache]\napplication/x-cache-only=cache-app.desktop;\n")

	b := &mimeappsBackend{env: x.env()}

	// 1. $XDG_CONFIG_HOME/gnome-mimeapps.list wins and sets ShadowedBy when desktop == "".
	got, err := b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatalf("GetDefault(text/plain): %v", err)
	}
	if got.Default == nil || got.Default.ID != "de-cfg-home.desktop" {
		t.Fatalf("expected de-cfg-home.desktop, got %+v", got)
	}
	wantShadow := filepath.Join(x.configHome, "gnome-mimeapps.list")
	if got.ShadowedBy != wantShadow {
		t.Fatalf("expected ShadowedBy=%q, got %q", wantShadow, got.ShadowedBy)
	}
	if !reflect.DeepEqual(got.Fallbacks, []string{"cfg-home.desktop"}) {
		t.Fatalf("unexpected fallbacks: %+v", got.Fallbacks)
	}

	// Explicit desktop="gnome" should NOT report ShadowedBy.
	gotExplicit, err := b.GetDefault("text/plain", "GNOME")
	if err != nil {
		t.Fatalf("GetDefault(text/plain, GNOME): %v", err)
	}
	if gotExplicit.Default == nil || gotExplicit.Default.ID != "de-cfg-home.desktop" {
		t.Fatalf("expected de-cfg-home.desktop, got %+v", gotExplicit)
	}
	if gotExplicit.ShadowedBy != "" {
		t.Fatalf("expected empty ShadowedBy for explicit desktop, got %q", gotExplicit.ShadowedBy)
	}

	// 2. Remove $XDG_CONFIG_HOME/gnome-mimeapps.list -> $XDG_CONFIG_HOME/mimeapps.list wins (not shadowed).
	if err := os.Remove(filepath.Join(x.configHome, "gnome-mimeapps.list")); err != nil {
		t.Fatal(err)
	}
	got, err = b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "cfg-home.desktop" || got.ShadowedBy != "" {
		t.Fatalf("expected cfg-home.desktop with no shadow, got %+v", got)
	}

	// 3. Remove $XDG_CONFIG_HOME/mimeapps.list -> $XDG_CONFIG_DIRS/gnome-mimeapps.list wins.
	if err := os.Remove(filepath.Join(x.configHome, "mimeapps.list")); err != nil {
		t.Fatal(err)
	}
	got, err = b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "de-cfg-sys.desktop" {
		t.Fatalf("expected de-cfg-sys.desktop, got %+v", got)
	}

	// 4. Remove $XDG_CONFIG_DIRS/gnome-mimeapps.list -> $XDG_CONFIG_DIRS/mimeapps.list wins.
	if err := os.Remove(filepath.Join(x.configDir, "gnome-mimeapps.list")); err != nil {
		t.Fatal(err)
	}
	got, err = b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "cfg-sys.desktop" {
		t.Fatalf("expected cfg-sys.desktop, got %+v", got)
	}

	// 5. Remove $XDG_CONFIG_DIRS/mimeapps.list -> $XDG_DATA_HOME/applications/mimeapps.list wins.
	if err := os.Remove(filepath.Join(x.configDir, "mimeapps.list")); err != nil {
		t.Fatal(err)
	}
	got, err = b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "data-home.desktop" {
		t.Fatalf("expected data-home.desktop, got %+v", got)
	}

	// 6. Remove $XDG_DATA_HOME/applications/mimeapps.list -> $XDG_DATA_DIRS/applications/mimeapps.list wins.
	if err := os.Remove(filepath.Join(x.dataHome, "applications", "mimeapps.list")); err != nil {
		t.Fatal(err)
	}
	got, err = b.GetDefault("text/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "data-sys.desktop" {
		t.Fatalf("expected data-sys.desktop, got %+v", got)
	}

	// 7. mimeinfo.cache fallback.
	got, err = b.GetDefault("application/x-cache-only", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "cache-app.desktop" {
		t.Fatalf("expected cache-app.desktop, got %+v", got)
	}
	if !strings.HasSuffix(got.Source, "mimeinfo.cache") {
		t.Fatalf("expected source mimeinfo.cache, got %q", got.Source)
	}

	// 8. .desktop fallback respecting [Removed Associations].
	writeTestFile(t, filepath.Join(x.configHome, "mimeapps.list"),
		"[Removed Associations]\napplication/x-desktop-only=a-desktop.desktop;\n")
	got, err = b.GetDefault("application/x-desktop-only", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default == nil || got.Default.ID != "b-desktop.desktop" {
		t.Fatalf("expected b-desktop.desktop (a-desktop removed), got %+v", got)
	}

	// 9. Unknown MIME type returns Default == nil.
	got, err = b.GetDefault("application/x-nonexistent-xyz", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Default != nil || got.MimeType != "application/x-nonexistent-xyz" {
		t.Fatalf("expected nil Default for unknown MIME, got %+v", got)
	}
}

func TestMissingDesktopTargets(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)
	sysApps := filepath.Join(x.dataDir, "applications")
	writeDesktopEntry(t, sysApps, "valid.desktop", "Valid App", "valid %u", "application/pdf;")
	writeDesktopEntry(t, sysApps, "backup.desktop", "Backup App", "backup %u", "application/pdf;")

	cfgFile := filepath.Join(x.configHome, "mimeapps.list")
	writeTestFile(t, cfgFile, strings.Join([]string{
		"[Default Applications]",
		"application/x-broken=missing.desktop;",
		"application/pdf=missing.desktop;valid.desktop;backup.desktop;",
		"",
	}, "\n"))

	b := &mimeappsBackend{env: x.env()}

	// Only missing entry -> reported with Installed: false and Source set.
	broken, err := b.GetDefault("application/x-broken", "")
	if err != nil {
		t.Fatalf("GetDefault(broken): %v", err)
	}
	if broken.Default == nil {
		t.Fatalf("expected non-nil Default for broken entry")
	}
	if broken.Default.ID != "missing.desktop" || broken.Default.Name != "missing.desktop" || broken.Default.Installed {
		t.Fatalf("unexpected broken Default: %+v", broken.Default)
	}
	if broken.Source != cfgFile {
		t.Fatalf("expected Source=%q, got %q", cfgFile, broken.Source)
	}

	// missing.desktop;valid.desktop;backup.desktop; -> valid.desktop wins, backup.desktop is fallback.
	pdf, err := b.GetDefault("application/pdf", "")
	if err != nil {
		t.Fatalf("GetDefault(pdf): %v", err)
	}
	if pdf.Default == nil || pdf.Default.ID != "valid.desktop" || !pdf.Default.Installed {
		t.Fatalf("expected valid.desktop installed default, got %+v", pdf)
	}
	if !reflect.DeepEqual(pdf.Fallbacks, []string{"backup.desktop"}) {
		t.Fatalf("expected fallback [backup.desktop], got %+v", pdf.Fallbacks)
	}
}

func TestSetAndUnsetPreserveCommentsAndOrder(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)
	x.desktop = "gnome"
	cfgPath := filepath.Join(x.configHome, "mimeapps.list")

	initial := strings.Join([]string{
		"# Top comment describing user defaults",
		"[Added Associations]",
		"text/plain=vim.desktop;",
		"",
		"[Default Applications]",
		"# Browser preference",
		"text/html=firefox.desktop;",
		"application/pdf=evince.desktop;",
		"",
		"[Removed Associations]",
		"text/plain=nano.desktop;",
		"",
	}, "\n")
	writeTestFile(t, cfgPath, initial)

	b := &mimeappsBackend{env: x.env()}

	// Update existing key in place.
	if err := b.SetDefault("text/html", []string{"chromium.desktop", "firefox.desktop"}, ""); err != nil {
		t.Fatalf("SetDefault update: %v", err)
	}
	// Add new key inside existing [Default Applications] section.
	if err := b.SetDefault("image/png", []string{"imv.desktop"}, ""); err != nil {
		t.Fatalf("SetDefault insert: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wantAfterSet := strings.Join([]string{
		"# Top comment describing user defaults",
		"[Added Associations]",
		"text/plain=vim.desktop;",
		"",
		"[Default Applications]",
		"# Browser preference",
		"text/html=chromium.desktop;firefox.desktop;",
		"application/pdf=evince.desktop;",
		"image/png=imv.desktop;",
		"",
		"[Removed Associations]",
		"text/plain=nano.desktop;",
		"",
	}, "\n")
	if string(raw) != wantAfterSet {
		t.Fatalf("mimeapps.list mismatch after SetDefault:\ngot:\n%s\nwant:\n%s", string(raw), wantAfterSet)
	}

	// ListConfigured returns sorted entries and detects shadowing if gnome-mimeapps.list sets one.
	writeTestFile(t, filepath.Join(x.configHome, "gnome-mimeapps.list"),
		"[Default Applications]\ntext/html=epiphany.desktop;\n")
	configured, err := b.ListConfigured("")
	if err != nil {
		t.Fatalf("ListConfigured: %v", err)
	}
	if len(configured) != 3 {
		t.Fatalf("expected 3 configured entries, got %d: %+v", len(configured), configured)
	}
	if configured[0].MimeType != "application/pdf" || configured[1].MimeType != "image/png" || configured[2].MimeType != "text/html" {
		t.Fatalf("entries not sorted by MimeType: %+v", configured)
	}
	if configured[2].ShadowedBy != filepath.Join(x.configHome, "gnome-mimeapps.list") {
		t.Fatalf("expected text/html to report ShadowedBy, got %+v", configured[2])
	}

	// Unset existing key preserves comments and other sections.
	removed, err := b.UnsetDefault("application/pdf", "")
	if err != nil || !removed {
		t.Fatalf("UnsetDefault(application/pdf) = (%v, %v), want (true, nil)", removed, err)
	}
	// Unset non-existent key returns (false, nil).
	removed, err = b.UnsetDefault("video/mp4", "")
	if err != nil || removed {
		t.Fatalf("UnsetDefault(video/mp4) = (%v, %v), want (false, nil)", removed, err)
	}

	raw, err = os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wantAfterUnset := strings.Join([]string{
		"# Top comment describing user defaults",
		"[Added Associations]",
		"text/plain=vim.desktop;",
		"",
		"[Default Applications]",
		"# Browser preference",
		"text/html=chromium.desktop;firefox.desktop;",
		"image/png=imv.desktop;",
		"",
		"[Removed Associations]",
		"text/plain=nano.desktop;",
		"",
	}, "\n")
	if string(raw) != wantAfterUnset {
		t.Fatalf("mimeapps.list mismatch after UnsetDefault:\ngot:\n%s\nwant:\n%s", string(raw), wantAfterUnset)
	}
}

func TestAtomicWriteCreatesParentDirsAndDesktopFile(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)
	x.configHome = filepath.Join(x.root, "nested", "does-not-exist", "config")
	b := &mimeappsBackend{env: x.env()}

	// ListConfigured and UnsetDefault on non-existent file return empty/false without error.
	list, err := b.ListConfigured("")
	if err != nil || len(list) != 0 {
		t.Fatalf("ListConfigured missing file = (%v, %v), want empty slice, nil", list, err)
	}
	removed, err := b.UnsetDefault("text/plain", "")
	if err != nil || removed {
		t.Fatalf("UnsetDefault missing file = (%v, %v), want false, nil", removed, err)
	}

	// SetDefault creates parent dirs and writes file atomically.
	if err := b.SetDefault("application/pdf", []string{"org.pwmt.zathura.desktop"}, "sway"); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}
	target := filepath.Join(x.configHome, "sway-mimeapps.list")
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read written target: %v", err)
	}
	want := "[Default Applications]\napplication/pdf=org.pwmt.zathura.desktop;\n"
	if string(data) != want {
		t.Fatalf("got %q, want %q", string(data), want)
	}

	// Ensure no leftover temp files in directory.
	entries, err := os.ReadDir(x.configHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "sway-mimeapps.list" {
		t.Fatalf("unexpected files in configHome: %+v", entries)
	}
}

func TestDesktopSubdirFlatteningAndHiddenMasking(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)
	userApps := filepath.Join(x.dataHome, "applications")
	sysApps := filepath.Join(x.dataDir, "applications")

	// System apps: kde4/app.desktop (subdir), masked.desktop, overridden.desktop.
	writeTestFile(t, filepath.Join(sysApps, "kde4", "app.desktop"), strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=KDE App",
		"Name[fr]=Application KDE",
		"Comment=Subdir entry",
		"Exec=kde-app %u",
		"TryExec=kde-app",
		"MimeType=text/plain;text/markdown;",
		"NoDisplay=true",
		"Terminal=true",
		"",
		"[Desktop Action NewWindow]",
		"Name=New Window",
		"Exec=kde-app --new",
		"",
	}, "\n"))
	writeDesktopEntry(t, sysApps, "masked.desktop", "System Masked", "masked", "text/plain;")
	writeDesktopEntry(t, sysApps, "overridden.desktop", "System Version", "sys-bin", "text/plain;")

	// User overrides: hide masked.desktop, override overridden.desktop.
	writeTestFile(t, filepath.Join(userApps, "masked.desktop"),
		"[Desktop Entry]\nType=Application\nName=Masked\nHidden=true\n")
	writeDesktopEntry(t, userApps, "overridden.desktop", "User Version", "user-bin", "text/html;")

	b := &mimeappsBackend{env: x.env()}
	apps, err := b.ListInstalled()
	if err != nil {
		t.Fatalf("ListInstalled: %v", err)
	}

	byID := make(map[string]domain.DesktopApp, len(apps))
	for _, a := range apps {
		byID[a.ID] = a
	}

	if _, found := byID["masked.desktop"]; found {
		t.Fatalf("expected masked.desktop with Hidden=true in user dir to mask system entry")
	}

	kde, ok := byID["kde4-app.desktop"]
	if !ok {
		t.Fatalf("expected flattened ID kde4-app.desktop in %+v", apps)
	}
	if kde.Name != "KDE App" || kde.Comment != "Subdir entry" || kde.Exec != "kde-app %u" || kde.TryExec != "kde-app" {
		t.Fatalf("unexpected kde4-app fields: %+v", kde)
	}
	if !kde.NoDisplay || !kde.Terminal || !kde.Installed {
		t.Fatalf("unexpected kde4-app flags: %+v", kde)
	}
	if !reflect.DeepEqual(kde.MimeTypes, []string{"text/plain", "text/markdown"}) {
		t.Fatalf("unexpected kde4-app MimeTypes: %+v", kde.MimeTypes)
	}

	ov, ok := byID["overridden.desktop"]
	if !ok {
		t.Fatalf("expected overridden.desktop in %+v", apps)
	}
	if ov.Name != "User Version" || ov.Exec != "user-bin" {
		t.Fatalf("expected user-dir entry to win over system entry, got %+v", ov)
	}
}

func TestGlobs2AndKnownMimes(t *testing.T) {
	t.Parallel()
	x := newTestXDG(t)

	writeTestFile(t, filepath.Join(x.dataDir, "mime", "globs2"), strings.Join([]string{
		"# system globs2",
		"50:text/plain:*.foo",
		"80:application/x-custom-foo:*.foo",
		"50:application/gzip:*.gz",
		"50:application/x-compressed-tar:*.tar.gz",
		"50:text/x-csrc:*.c:cs",
		"50:text/x-c++src:*.C:cs",
		"",
	}, "\n"))
	writeTestFile(t, filepath.Join(x.dataDir, "mime", "types"), strings.Join([]string{
		"# system types",
		"application/pdf",
		"text/html",
		"text/plain",
		"",
	}, "\n"))
	writeTestFile(t, filepath.Join(x.dataHome, "mime", "types"), "text/markdown\napplication/pdf\n")

	b := &mimeappsBackend{env: x.env()}

	// Higher weight wins (80 > 50).
	mt, err := b.MimeForExtension("foo")
	if err != nil || mt != "application/x-custom-foo" {
		t.Fatalf("MimeForExtension(foo) = (%q, %v), want application/x-custom-foo", mt, err)
	}
	// Leading dot accepted.
	mt, err = b.MimeForExtension(".foo")
	if err != nil || mt != "application/x-custom-foo" {
		t.Fatalf("MimeForExtension(.foo) = (%q, %v), want application/x-custom-foo", mt, err)
	}
	// Longer suffix wins on equal weight (*.tar.gz > *.gz).
	mt, err = b.MimeForExtension("tar.gz")
	if err != nil || mt != "application/x-compressed-tar" {
		t.Fatalf("MimeForExtension(tar.gz) = (%q, %v), want application/x-compressed-tar", mt, err)
	}
	// Case-sensitive flag (:cs).
	mt, err = b.MimeForExtension("C")
	if err != nil || mt != "text/x-c++src" {
		t.Fatalf("MimeForExtension(C) = (%q, %v), want text/x-c++src", mt, err)
	}
	// Fallback to Go's mime.TypeByExtension (strips ; charset=...).
	mt, err = b.MimeForExtension(".html")
	if err != nil || mt != "text/html" {
		t.Fatalf("MimeForExtension(.html) = (%q, %v), want text/html", mt, err)
	}
	// Unknown extension returns ("", nil).
	mt, err = b.MimeForExtension("zzzzunknownext999")
	if err != nil || mt != "" {
		t.Fatalf("MimeForExtension(unknown) = (%q, %v), want (\"\", nil)", mt, err)
	}

	// KnownMimes with prefix filtering, deduplicated & sorted.
	textMimes, err := b.KnownMimes("text/")
	if err != nil {
		t.Fatalf("KnownMimes(text/): %v", err)
	}
	wantText := []string{"text/html", "text/markdown", "text/plain", "text/x-c++src", "text/x-csrc"}
	if !reflect.DeepEqual(textMimes, wantText) {
		t.Fatalf("KnownMimes(text/) = %+v, want %+v", textMimes, wantText)
	}
}

type fakeRunner struct {
	bins  map[string]bool
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	if f.runFn == nil {
		return "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	return f.runFn(name, args...)
}

func TestXdgMimeBackend(t *testing.T) {
	t.Parallel()
	t.Run("probe missing vs present", func(t *testing.T) {
		t.Parallel()
		fMissing := XdgMimeFactory(&fakeRunner{})
		if fMissing.Name != "xdg-mime" || fMissing.Priority != 50 {
			t.Fatalf("unexpected metadata: name=%q priority=%d", fMissing.Name, fMissing.Priority)
		}
		if res := fMissing.Probe(); res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}

		fOK := XdgMimeFactory(&fakeRunner{bins: map[string]bool{"xdg-mime": true}})
		if res := fOK.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})

	t.Run("does not implement DefaultAppsManager", func(t *testing.T) {
		t.Parallel()
		b, err := XdgMimeFactory(&fakeRunner{bins: map[string]bool{"xdg-mime": true}}).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		if _, ok := b.(domain.DefaultAppsManager); ok {
			t.Fatalf("xdg-mime backend must NOT implement domain.DefaultAppsManager")
		}
	})

	t.Run("get and set with enrichment and validation", func(t *testing.T) {
		t.Parallel()
		x := newTestXDG(t)
		writeDesktopEntry(t, filepath.Join(x.dataDir, "applications"), "firefox.desktop", "Firefox", "firefox %u", "text/html;")
		writeTestFile(t, filepath.Join(x.dataDir, "mime", "globs2"), "50:application/x-test:*.tst\n")

		var lastCmd []string
		r := &fakeRunner{
			bins: map[string]bool{"xdg-mime": true},
			runFn: func(name string, args ...string) (string, error) {
				lastCmd = append([]string{name}, args...)
				if name == "xdg-mime" && len(args) == 3 && args[0] == "query" && args[1] == "default" {
					switch args[2] {
					case "text/html":
						return "firefox.desktop\n", nil
					case "application/x-missing":
						return "ghost.desktop\n", nil
					case "application/x-none":
						return "\n", nil
					}
				}
				if name == "xdg-mime" && len(args) == 3 && args[0] == "default" {
					return "", nil
				}
				return "", errors.New("unexpected command")
			},
		}

		b, err := xdgMimeFactoryWithEnv(r, x.env()).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}

		// Installed enrichment.
		got, err := b.GetDefault("text/html", "")
		if err != nil {
			t.Fatalf("GetDefault(text/html): %v", err)
		}
		if got.Default == nil || got.Default.ID != "firefox.desktop" || got.Default.Name != "Firefox" || !got.Default.Installed {
			t.Fatalf("unexpected enriched default: %+v", got)
		}

		// Uninstalled desktop ID returned with Installed: false.
		gotMissing, err := b.GetDefault("application/x-missing", "")
		if err != nil {
			t.Fatalf("GetDefault(missing): %v", err)
		}
		if gotMissing.Default == nil || gotMissing.Default.ID != "ghost.desktop" || gotMissing.Default.Installed {
			t.Fatalf("unexpected missing default: %+v", gotMissing)
		}

		// Empty output -> Default == nil.
		gotNone, err := b.GetDefault("application/x-none", "")
		if err != nil {
			t.Fatalf("GetDefault(none): %v", err)
		}
		if gotNone.Default != nil {
			t.Fatalf("expected nil Default, got %+v", gotNone)
		}

		// Rejects --desktop on GetDefault.
		if _, err := b.GetDefault("text/html", "gnome"); err == nil || !strings.Contains(err.Error(), "mimeapps") {
			t.Fatalf("expected error suggesting mimeapps for --desktop on GetDefault, got %v", err)
		}

		// SetDefault succeeds with single desktop ID.
		if err := b.SetDefault("text/html", []string{"firefox.desktop"}, ""); err != nil {
			t.Fatalf("SetDefault: %v", err)
		}
		if !reflect.DeepEqual(lastCmd, []string{"xdg-mime", "default", "firefox.desktop", "text/html"}) {
			t.Fatalf("unexpected xdg-mime command: %+v", lastCmd)
		}

		// Rejects --desktop on SetDefault.
		if err := b.SetDefault("text/html", []string{"firefox.desktop"}, "gnome"); err == nil || !strings.Contains(err.Error(), "mimeapps") {
			t.Fatalf("expected error suggesting mimeapps for --desktop on SetDefault, got %v", err)
		}

		// Rejects multiple desktop IDs on SetDefault.
		if err := b.SetDefault("text/html", []string{"firefox.desktop", "chromium.desktop"}, ""); err == nil || !strings.Contains(err.Error(), "mimeapps") {
			t.Fatalf("expected error suggesting mimeapps for multiple desktop IDs, got %v", err)
		}

		// Shared helpers work through xdg-mime backend.
		apps, err := b.ListInstalled()
		if err != nil || len(apps) != 1 || apps[0].ID != "firefox.desktop" {
			t.Fatalf("ListInstalled = (%+v, %v)", apps, err)
		}
		mt, err := b.MimeForExtension("tst")
		if err != nil || mt != "application/x-test" {
			t.Fatalf("MimeForExtension(tst) = (%q, %v)", mt, err)
		}
		known, err := b.KnownMimes("application/")
		if err != nil || !reflect.DeepEqual(known, []string{"application/x-test"}) {
			t.Fatalf("KnownMimes = (%+v, %v)", known, err)
		}
	})
}
