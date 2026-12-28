//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
)

func setupIsolatedXDGApps(t *testing.T) (xdgConfig, xdgData string, env []envOption) {
	t.Helper()
	xdgConfig, base := isolatedConfigOpts(t)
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

	pathEnv := binDir
	if curPath := os.Getenv("PATH"); curPath != "" {
		pathEnv = binDir + string(os.PathListSeparator) + curPath
	}

	env = append(append([]envOption(nil), base...),
		withEnv("PATH", pathEnv),
		withEnv("XDG_DATA_HOME", xdgData),
		withEnv("XDG_DATA_DIRS", xdgDataDirs),
		withEnv("XDG_CONFIG_DIRS", xdgConfigDirs),
		withEnv("XDG_CURRENT_DESKTOP", ""),
	)
	return xdgConfig, xdgData, env
}

func TestDefaultAppsMimeappsLifecycle(t *testing.T) {
	xdgConfig, _, env := setupIsolatedXDGApps(t)

	// Seed a user comment in mimeapps.list so we can verify preservation across writes.
	mimeappsPath := filepath.Join(xdgConfig, "mimeapps.list")
	if err := os.WriteFile(mimeappsPath, []byte("# user-managed mimeapps\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Set browser role using reverse-DNS leaf name ("firefox").
	setRes := mustRunConf(t, []string{"--json", "default-apps", "set", "browser", "firefox"}, env...)
	setPayload := mustJSON[struct {
		Target        string            `json:"target"`
		ResolvedMimes []string          `json:"resolved_mimes"`
		Default       domain.DesktopApp `json:"default"`
		DryRun        bool              `json:"dry_run"`
	}](t, setRes.Stdout)
	if setPayload.Target != "browser" || len(setPayload.ResolvedMimes) != 4 {
		t.Fatalf("unexpected set browser payload: %+v", setPayload)
	}
	if setPayload.Default.ID != "org.mozilla.firefox.desktop" {
		t.Fatalf("unexpected default app: %+v", setPayload.Default)
	}

	getBrowser := mustJSON[struct {
		Target     string             `json:"target"`
		Consistent bool               `json:"consistent"`
		Default    *domain.DesktopApp `json:"default"`
		Source     string             `json:"source"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "browser"}, env...).Stdout)
	if !getBrowser.Consistent || getBrowser.Default == nil || getBrowser.Default.ID != "org.mozilla.firefox.desktop" {
		t.Fatalf("unexpected get browser JSON: %+v", getBrowser)
	}
	if getBrowser.Source != mimeappsPath {
		t.Errorf("browser source = %q, want %q", getBrowser.Source, mimeappsPath)
	}

	// 2. Set via file extension (.pdf) with fallback chain.
	mustRunConf(t, []string{"default-apps", "set", ".pdf", "zathura", "firefox"}, env...)
	getPDF := mustJSON[struct {
		Consistent bool               `json:"consistent"`
		Default    *domain.DesktopApp `json:"default"`
		Fallbacks  []string           `json:"fallbacks"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "application/pdf"}, env...).Stdout)
	if !getPDF.Consistent || getPDF.Default == nil || getPDF.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("unexpected get pdf JSON: %+v", getPDF)
	}
	if len(getPDF.Fallbacks) != 1 || getPDF.Fallbacks[0] != "org.mozilla.firefox.desktop" {
		t.Fatalf("unexpected pdf fallbacks: %+v", getPDF.Fallbacks)
	}

	// 3. Set via URI scheme (mailto:).
	mustRunConf(t, []string{"default-apps", "set", "mailto:", "firefox"}, env...)
	getMail := mustJSON[struct {
		Default *domain.DesktopApp `json:"default"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "mail"}, env...).Stdout)
	if getMail.Default == nil || getMail.Default.ID != "org.mozilla.firefox.desktop" {
		t.Fatalf("unexpected get mail JSON: %+v", getMail)
	}

	// 4. Create a mixed role state and confirm list & get surface it clearly.
	mustRunConf(t, []string{"default-apps", "set", "text/html", "chromium"}, env...)
	getMixed := mustJSON[struct {
		Consistent bool                 `json:"consistent"`
		Entries    []domain.MimeDefault `json:"entries"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "browser"}, env...).Stdout)
	if getMixed.Consistent {
		t.Fatalf("expected browser role to be inconsistent after changing text/html")
	}
	listText := mustRunConf(t, []string{"--no-color", "default-apps", "list"}, env...).Stdout
	if !strings.Contains(listText, "mixed (2)") || !strings.Contains(listText, "Zathura") {
		t.Errorf("unexpected default-apps list output:\n%s", listText)
	}

	// 5. list --all returns every explicit entry in mimeapps.list.
	allEntries := mustJSON[[]domain.MimeDefault](t, mustRunConf(t, []string{"--json", "default-apps", "list", "--all"}, env...).Stdout)
	if len(allEntries) < 6 {
		t.Fatalf("expected at least 6 configured MIME entries, got %d", len(allEntries))
	}

	// 6. --dry-run does not modify mimeapps.list.
	beforeDryRun, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatal(err)
	}
	dryRes := mustJSON[struct {
		DryRun bool `json:"dry_run"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "set", "pdf", "firefox", "--dry-run"}, env...).Stdout)
	if !dryRes.DryRun {
		t.Fatalf("expected dry_run=true")
	}
	afterDryRun, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeDryRun) != string(afterDryRun) {
		t.Fatalf("--dry-run modified mimeapps.list")
	}

	// 7. Unset removes application/pdf while preserving user comment and other entries.
	unsetRes := mustJSON[struct {
		Removed []string `json:"removed"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "unset", "pdf"}, env...).Stdout)
	if len(unsetRes.Removed) != 1 || unsetRes.Removed[0] != "application/pdf" {
		t.Fatalf("unexpected unset result: %+v", unsetRes)
	}
	rawAfterUnset, err := os.ReadFile(mimeappsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAfterUnset), "# user-managed mimeapps") {
		t.Errorf("user comment was lost from mimeapps.list:\n%s", string(rawAfterUnset))
	}
	if strings.Contains(string(rawAfterUnset), "application/pdf=") {
		t.Errorf("application/pdf still present after unset:\n%s", string(rawAfterUnset))
	}

	// 8. Desktop-specific override (--desktop gnome) shadows generic mimeapps.list under XDG_CURRENT_DESKTOP=GNOME.
	mustRunConf(t, []string{"default-apps", "set", "pdf", "zathura"}, env...)
	mustRunConf(t, []string{"default-apps", "set", "pdf", "firefox", "--desktop", "gnome"}, env...)
	gnomeEnv := append(append([]envOption(nil), env...), withEnv("XDG_CURRENT_DESKTOP", "GNOME"))
	shadowed := mustJSON[struct {
		Default    *domain.DesktopApp `json:"default"`
		ShadowedBy string             `json:"shadowed_by"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "pdf"}, gnomeEnv...).Stdout)
	if shadowed.Default == nil || shadowed.Default.ID != "org.mozilla.firefox.desktop" {
		t.Fatalf("expected gnome-mimeapps.list override to win, got %+v", shadowed)
	}
	wantGnomePath := filepath.Join(xdgConfig, "gnome-mimeapps.list")
	if shadowed.ShadowedBy != wantGnomePath {
		t.Errorf("shadowed_by = %q, want %q", shadowed.ShadowedBy, wantGnomePath)
	}

	// 9. Config alias in [aliases.default_apps] resolves during set.
	confDir := filepath.Join(xdgConfig, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgContent := "[aliases.default_apps]\nreader = \"org.pwmt.zathura.desktop\"\n"
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunConf(t, []string{"default-apps", "set", "pdf", "reader"}, env...)
	getAliased := mustJSON[struct {
		Default *domain.DesktopApp `json:"default"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "pdf"}, env...).Stdout)
	if getAliased.Default == nil || getAliased.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("alias resolution failed: %+v", getAliased)
	}
}

func TestDefaultAppsXdgMimeBackend(t *testing.T) {
	requireTool(t, "xdg-mime")
	_, _, env := setupIsolatedXDGApps(t)

	// Force xdg-mime via --backend flag (and also verify CONF_BACKENDS_DEFAULT_APPS env override).
	mustRunConf(t, []string{"default-apps", "--backend", "xdg-mime", "set", "application/pdf", "zathura"}, env...)

	xdgEnv := append(append([]envOption(nil), env...), withEnv("CONF_BACKENDS_DEFAULT_APPS", "xdg-mime"))
	getRes := mustJSON[struct {
		Default *domain.DesktopApp `json:"default"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "application/pdf"}, xdgEnv...).Stdout)
	if getRes.Default == nil || getRes.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("xdg-mime get pdf returned %+v, want org.pwmt.zathura.desktop", getRes.Default)
	}

	// Operations requiring DefaultAppsManager fail cleanly with guidance.
	for _, args := range [][]string{
		{"default-apps", "--backend", "xdg-mime", "list", "--all"},
		{"default-apps", "--backend", "xdg-mime", "unset", "pdf"},
	} {
		res := runConf(t, args, env...)
		if res.Code == 0 {
			t.Errorf("expected %v to fail on xdg-mime backend, but it succeeded", args)
		}
		if !strings.Contains(res.Stderr, "mimeapps") {
			t.Errorf("expected %v stderr to mention mimeapps, got: %s", args, res.Stderr)
		}
	}
}
