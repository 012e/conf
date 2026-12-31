package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestDefaultAppsMimeappsRoundTrip(t *testing.T) {
	t.Parallel()

	xdgConfig, baseOpts := testkit.IsolatedConfigOpts(t)
	xdgData := t.TempDir()
	xdgDataDirs := t.TempDir()
	xdgConfigDirs := t.TempDir()

	// Create stub .desktop files.
	appsDir := filepath.Join(xdgData, "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatalf("mkdir applications: %v", err)
	}
	firefoxDesktop := `[Desktop Entry]
Type=Application
Name=Firefox
Exec=/bin/true %u
MimeType=x-scheme-handler/http;x-scheme-handler/https;text/html;application/pdf;
`
	zathuraDesktop := `[Desktop Entry]
Type=Application
Name=Zathura
Exec=/bin/true %f
MimeType=application/pdf;
`
	if err := os.WriteFile(filepath.Join(appsDir, "org.mozilla.firefox.desktop"), []byte(firefoxDesktop), 0o644); err != nil {
		t.Fatalf("write firefox desktop: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "org.pwmt.zathura.desktop"), []byte(zathuraDesktop), 0o644); err != nil {
		t.Fatalf("write zathura desktop: %v", err)
	}

	// Seed user comment in mimeapps.list.
	mimeappsPath := filepath.Join(xdgConfig, "mimeapps.list")
	if err := os.WriteFile(mimeappsPath, []byte("# user-managed mimeapps\n"), 0o644); err != nil {
		t.Fatalf("seed mimeapps.list: %v", err)
	}

	// Configure alias under [aliases.default_apps].
	confDir := filepath.Join(xdgConfig, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir conf dir: %v", err)
	}
	confTOML := "[aliases.default_apps]\nff = \"org.mozilla.firefox.desktop\"\n"
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte(confTOML), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	opts := testkit.ExtendEnv(baseOpts,
		testkit.WithEnv("XDG_DATA_HOME", xdgData),
		testkit.WithEnv("XDG_DATA_DIRS", xdgDataDirs),
		testkit.WithEnv("XDG_CONFIG_DIRS", xdgConfigDirs),
	)

	// role set/get browser firefox.
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "role", "set", "browser", "firefox"}, opts...)
	browser := testkit.MustJSON[domain.MimeDefault](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "--backend", "mimeapps", "role", "get", "browser"}, opts...).Stdout)
	if browser.Default == nil || browser.Default.ID != "org.mozilla.firefox.desktop" {
		t.Fatalf("browser default = %+v, want org.mozilla.firefox.desktop", browser.Default)
	}

	// mime set with fallback.
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "mime", "set", "application/pdf", "zathura", "firefox"}, opts...)
	pdf := testkit.MustJSON[domain.MimeDefault](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "--backend", "mimeapps", "mime", "get", "application/pdf"}, opts...).Stdout)
	if pdf.Default == nil || pdf.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("pdf default = %+v, want org.pwmt.zathura.desktop", pdf.Default)
	}
	if !slices.Contains(pdf.Fallbacks, "org.mozilla.firefox.desktop") {
		t.Errorf("pdf fallbacks = %v, want org.mozilla.firefox.desktop", pdf.Fallbacks)
	}

	// --dry-run does not modify mimeapps.list.
	beforeDry, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatalf("read mimeapps before dry-run: %v", err)
	}
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "role", "set", "--dry-run", "pdf", "firefox"}, opts...)
	afterDry, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatalf("read mimeapps after dry-run: %v", err)
	}
	if string(beforeDry) != string(afterDry) {
		t.Errorf("--dry-run modified mimeapps.list:\nbefore:\n%s\nafter:\n%s", beforeDry, afterDry)
	}

	// role unset pdf removes application/pdf= while preserving comment.
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "role", "unset", "pdf"}, opts...)
	afterUnset, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatalf("read mimeapps after unset: %v", err)
	}
	content := string(afterUnset)
	if !strings.Contains(content, "# user-managed mimeapps") {
		t.Errorf("comment lost after unset:\n%s", content)
	}
	if strings.Contains(content, "application/pdf=") {
		t.Errorf("application/pdf= still present after unset:\n%s", content)
	}

	// --desktop gnome shadows generic mimeapps.list under XDG_CURRENT_DESKTOP=GNOME.
	gnomeOpts := testkit.ExtendEnv(opts, testkit.WithEnv("XDG_CURRENT_DESKTOP", "GNOME"))
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "--desktop", "gnome", "mime", "set", "application/pdf", "zathura"}, gnomeOpts...)
	gnomePDF := testkit.MustJSON[domain.MimeDefault](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "--backend", "mimeapps", "mime", "get", "application/pdf"}, gnomeOpts...).Stdout)
	if gnomePDF.Default == nil || gnomePDF.Default.ID != "org.pwmt.zathura.desktop" {
		t.Errorf("gnome pdf default = %+v, want org.pwmt.zathura.desktop", gnomePDF.Default)
	}
	if !strings.Contains(gnomePDF.Source, "gnome-mimeapps.list") {
		t.Errorf("gnome pdf source = %q, want gnome-mimeapps.list", gnomePDF.Source)
	}

	// [aliases.default_apps] resolves alias.
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "mimeapps", "mime", "set", "text/plain", "ff"}, opts...)
	txt := testkit.MustJSON[domain.MimeDefault](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "--backend", "mimeapps", "mime", "get", "text/plain"}, opts...).Stdout)
	if txt.Default == nil || txt.Default.ID != "org.mozilla.firefox.desktop" {
		t.Errorf("alias text/plain default = %+v, want org.mozilla.firefox.desktop", txt.Default)
	}
}
