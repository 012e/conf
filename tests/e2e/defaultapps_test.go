//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func setupIsolatedXDGApps(t *testing.T) (xdgConfig, xdgData string, env []testkit.EnvOption) {
	t.Helper()
	xdgConfig, base := testkit.IsolatedConfigOpts(t)
	xdgData = t.TempDir()
	xdgConfigDirs := t.TempDir()
	xdgDataDirs := t.TempDir()
	binDir := t.TempDir()

	appsDir := filepath.Join(xdgData, "applications")
	mimeDir := filepath.Join(xdgData, "mime")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mimeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Provide stub executables in PATH so xdg-mime's desktop_file_to_binary check
	// treats the fixture .desktop entries as installed in minimal environments.
	for _, bin := range []string{"firefox", "chromium", "zathura"} {
		if err := os.WriteFile(filepath.Join(binDir, bin), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	desktopFiles := map[string]string{
		"org.mozilla.firefox.desktop": `[Desktop Entry]
Type=Application
Name=Firefox
Exec=firefox %u
MimeType=x-scheme-handler/http;x-scheme-handler/https;text/html;application/xhtml+xml;x-scheme-handler/mailto;application/pdf;
`,
		"chromium.desktop": `[Desktop Entry]
Type=Application
Name=Chromium
Exec=chromium %U
MimeType=x-scheme-handler/http;x-scheme-handler/https;text/html;application/xhtml+xml;
`,
		"org.pwmt.zathura.desktop": `[Desktop Entry]
Type=Application
Name=Zathura
Exec=zathura %U
MimeType=application/pdf;
`,
	}
	for name, body := range desktopFiles {
		if err := os.WriteFile(filepath.Join(appsDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	globs2 := "50:application/pdf:*.pdf\n50:text/html:*.html\n"
	if err := os.WriteFile(filepath.Join(mimeDir, "globs2"), []byte(globs2), 0o644); err != nil {
		t.Fatal(err)
	}

	env = testkit.ExtendEnv(base,
		testkit.WithPrependedPath(binDir),
		testkit.WithEnv("XDG_DATA_HOME", xdgData),
		testkit.WithEnv("XDG_DATA_DIRS", xdgDataDirs),
		testkit.WithEnv("XDG_CONFIG_DIRS", xdgConfigDirs),
		testkit.WithEnv("XDG_CURRENT_DESKTOP", ""),
	)
	return xdgConfig, xdgData, env
}

func TestDefaultAppsXdgMimeBackend(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	requireTool(t, "xdg-mime")
	_, _, env := setupIsolatedXDGApps(t)

	// Force xdg-mime via --backend flag (and verify CONF_BACKENDS_DEFAULT_APPS env override).
	testkit.MustRunConf(t, []string{"default-apps", "--backend", "xdg-mime", "mime", "set", "application/pdf", "zathura"}, env...)

	xdgEnv := testkit.ExtendEnv(env, testkit.WithEnv("CONF_BACKENDS_DEFAULT_APPS", "xdg-mime"))
	getRes := testkit.MustJSON[struct {
		Default *domain.DesktopApp `json:"default"`
	}](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "mime", "get", "application/pdf"}, xdgEnv...).Stdout)
	if getRes.Default == nil || getRes.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("xdg-mime get pdf returned %+v, want org.pwmt.zathura.desktop", getRes.Default)
	}

	// Operations requiring DefaultAppsManager fail cleanly with guidance.
	for _, args := range [][]string{
		{"default-apps", "--backend", "xdg-mime", "mime", "list"},
		{"default-apps", "--backend", "xdg-mime", "role", "unset", "pdf"},
	} {
		res := testkit.RunConf(t, args, env...)
		if res.Code == 0 {
			t.Errorf("expected %v to fail on xdg-mime backend, but it succeeded", args)
		}
		if !strings.Contains(res.Stderr, "mimeapps") {
			t.Errorf("expected %v stderr to mention mimeapps, got: %s", args, res.Stderr)
		}
	}

	// xdg-mime backend rejects --desktop and multiple fallback apps cleanly in JSON mode.
	for _, args := range [][]string{
		{"--json", "default-apps", "--backend", "xdg-mime", "mime", "set", "application/pdf", "zathura", "--desktop", "gnome"},
		{"--json", "default-apps", "--backend", "xdg-mime", "mime", "set", "application/pdf", "zathura", "firefox"},
	} {
		r := testkit.RunConf(t, args, env...)
		testkit.AssertCleanJSONError(t, r, 1, "mimeapps")
	}
}
