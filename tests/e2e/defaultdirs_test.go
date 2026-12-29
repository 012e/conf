//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
)

func setupIsolatedUserDirs(t *testing.T) (home, xdgConfig string, env []envOption) {
	t.Helper()
	xdgConfig, base := isolatedConfigOpts(t)
	home = t.TempDir()
	env = append(append([]envOption(nil), base...),
		withEnv("HOME", home),
	)
	return home, xdgConfig, env
}

func TestDefaultDirsUserDirsLifecycle(t *testing.T) {
	t.Parallel()
	home, xdgConfig, env := setupIsolatedUserDirs(t)
	userDirsPath := filepath.Join(xdgConfig, "user-dirs.dirs")

	// 1. Fresh state (user-dirs.dirs absent): list returns 8 standard dirs with defaults.
	initial := mustJSON[[]domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "list"}, env...).Stdout)
	if len(initial) != 8 {
		t.Fatalf("expected 8 user dirs, got %d", len(initial))
	}
	for _, d := range initial {
		if d.Source != "default" {
			t.Errorf("%s source = %q, want default", d.Key, d.Source)
		}
		if d.Key == domain.UserDirDesktop {
			want := filepath.Join(home, "Desktop")
			if d.Path != want || d.Disabled {
				t.Errorf("DESKTOP = %+v, want path=%s disabled=false", d, want)
			}
		} else if d.Path != home || !d.Disabled {
			t.Errorf("%s = %+v, want path=%s disabled=true", d.Key, d, home)
		}
	}

	// 2. Seed a user comment in user-dirs.dirs and verify preservation across edits.
	if err := os.WriteFile(userDirsPath, []byte("# user-managed dirs\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Set download with ~/dl --mkdir.
	dlTarget := filepath.Join(home, "dl")
	setRes := mustJSON[struct {
		Name    string `json:"name"`
		Key     string `json:"key"`
		Path    string `json:"path"`
		Created bool   `json:"created"`
		Exists  bool   `json:"exists"`
		DryRun  bool   `json:"dry_run"`
	}](t, mustRunConf(t, []string{"--json", "default-dirs", "set", "download", "~/dl", "--mkdir"}, env...).Stdout)
	if setRes.Name != "download" || setRes.Key != "DOWNLOAD" || setRes.Path != dlTarget || !setRes.Created || !setRes.Exists || setRes.DryRun {
		t.Fatalf("unexpected set payload: %+v", setRes)
	}

	// Text get prints exact path; alias "downloads" works.
	gotText := strings.TrimSpace(mustRunConf(t, []string{"default-dirs", "get", "download"}, env...).Stdout)
	if gotText != dlTarget {
		t.Fatalf("get download = %q, want %q", gotText, dlTarget)
	}
	gotJSON := mustJSON[domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "get", "downloads"}, env...).Stdout)
	if gotJSON.Path != dlTarget || !gotJSON.Exists || gotJSON.Disabled || gotJSON.Source != userDirsPath {
		t.Fatalf("unexpected get downloads JSON: %+v", gotJSON)
	}

	// 4. Set path with spaces and path outside $HOME.
	docsDir := filepath.Join(home, "My Docs")
	mustRunConf(t, []string{"default-dirs", "set", "docs", docsDir, "--mkdir"}, env...)
	if got := strings.TrimSpace(mustRunConf(t, []string{"default-dirs", "get", "documents"}, env...).Stdout); got != docsDir {
		t.Fatalf("get documents = %q, want %q", got, docsDir)
	}

	extVideos := t.TempDir()
	mustRunConf(t, []string{"default-dirs", "set", "videos", extVideos}, env...)
	gotVid := mustJSON[domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "get", "videos"}, env...).Stdout)
	if gotVid.Path != extVideos || gotVid.Raw != extVideos || !gotVid.Exists || gotVid.Disabled {
		t.Fatalf("unexpected external videos dir: %+v", gotVid)
	}

	// 5. Disable a dir by setting it to ~.
	mustRunConf(t, []string{"default-dirs", "set", "templates", "~"}, env...)
	gotTpl := mustJSON[domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "get", "templates"}, env...).Stdout)
	if !gotTpl.Disabled || gotTpl.Path != home {
		t.Fatalf("expected templates disabled at %s, got %+v", home, gotTpl)
	}
	listText := mustRunConf(t, []string{"--no-color", "default-dirs", "list"}, env...).Stdout
	if !strings.Contains(listText, "disabled") || !strings.Contains(listText, "~/dl") {
		t.Errorf("unexpected default-dirs list output:\n%s", listText)
	}

	// 6. --dry-run on set and unset does not modify user-dirs.dirs or create dirs.
	beforeDry, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	dryDir := filepath.Join(home, "DryMusic")
	mustRunConf(t, []string{"default-dirs", "set", "music", dryDir, "--mkdir", "--dry-run"}, env...)
	if _, err := os.Stat(dryDir); !os.IsNotExist(err) {
		t.Fatalf("--dry-run created directory %s", dryDir)
	}
	mustRunConf(t, []string{"default-dirs", "unset", "download", "--dry-run"}, env...)
	afterDry, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeDry) != string(afterDry) {
		t.Fatalf("--dry-run modified user-dirs.dirs")
	}

	// 7. Reject setting a regular file.
	regFile := filepath.Join(home, "regular-file")
	if err := os.WriteFile(regFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := runConf(t, []string{"default-dirs", "set", "pictures", regFile}, env...); res.Code == 0 {
		t.Fatalf("expected setting regular file to fail")
	}

	// 8. Unset removes XDG_DOWNLOAD_DIR while preserving comment and other entries.
	unsetRes := mustJSON[struct {
		Removed bool `json:"removed"`
	}](t, mustRunConf(t, []string{"--json", "default-dirs", "unset", "download"}, env...).Stdout)
	if !unsetRes.Removed {
		t.Fatalf("expected download to be removed")
	}
	rawAfterUnset, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAfterUnset), "# user-managed dirs") {
		t.Errorf("user comment lost from user-dirs.dirs:\n%s", string(rawAfterUnset))
	}
	if strings.Contains(string(rawAfterUnset), "XDG_DOWNLOAD_DIR=") {
		t.Errorf("XDG_DOWNLOAD_DIR still present after unset:\n%s", string(rawAfterUnset))
	}

	// 9. Config alias in [aliases.default_dirs] resolves during get/set.
	confDir := filepath.Join(xdgConfig, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgContent := "[aliases.default_dirs]\nsongs = \"music\"\n"
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}
	musicDir := filepath.Join(home, "Tunes")
	mustRunConf(t, []string{"default-dirs", "set", "songs", musicDir, "--mkdir"}, env...)
	if got := strings.TrimSpace(mustRunConf(t, []string{"default-dirs", "get", "songs"}, env...).Stdout); got != musicDir {
		t.Fatalf("alias get songs = %q, want %q", got, musicDir)
	}
}

func TestDefaultDirsCompletion(t *testing.T) {
	t.Parallel()
	home, _, env := setupIsolatedUserDirs(t)

	mustRunConf(t, []string{"default-dirs", "set", "download", filepath.Join(home, "dl"), "--mkdir"}, env...)

	getComp := mustRunConf(t, []string{"__complete", "default-dirs", "get", ""}, env...).Stdout
	if !strings.Contains(getComp, "download") || !strings.Contains(getComp, "documents") {
		t.Errorf("unexpected default-dirs get completion:\n%s", getComp)
	}

	setComp := mustRunConf(t, []string{"__complete", "default-dirs", "set", ""}, env...).Stdout
	if !strings.Contains(setComp, "pictures") {
		t.Errorf("unexpected default-dirs set completion:\n%s", setComp)
	}

	unsetComp := mustRunConf(t, []string{"__complete", "default-dirs", "unset", ""}, env...).Stdout
	if !strings.Contains(unsetComp, "download") || strings.Contains(unsetComp, "pictures") {
		t.Errorf("unexpected default-dirs unset completion (expected only configured download):\n%s", unsetComp)
	}
}

func TestDefaultDirsXdgUserDirsBackend(t *testing.T) {
	t.Parallel()
	requireTool(t, "xdg-user-dir")
	requireTool(t, "xdg-user-dirs-update")
	home, _, env := setupIsolatedUserDirs(t)

	dlDir := filepath.Join(home, "xdg-dl")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}

	mustRunConf(t, []string{"default-dirs", "--backend", "xdg-user-dirs", "set", "download", dlDir}, env...)

	xdgEnv := append(append([]envOption(nil), env...), withEnv("CONF_BACKENDS_DEFAULT_DIRS", "xdg-user-dirs"))
	got := mustJSON[domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "get", "download"}, xdgEnv...).Stdout)
	if got.Path != dlDir || got.Source != "xdg-user-dir" {
		t.Fatalf("xdg-user-dirs get download = %+v, want path=%s source=xdg-user-dir", got, dlDir)
	}

	list := mustJSON[[]domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "list"}, xdgEnv...).Stdout)
	if len(list) != 8 {
		t.Fatalf("expected 8 dirs from xdg-user-dirs list, got %d", len(list))
	}

	// unset requires DefaultDirsManager and fails cleanly with guidance.
	res := runConf(t, []string{"default-dirs", "--backend", "xdg-user-dirs", "unset", "download"}, env...)
	if res.Code == 0 {
		t.Fatalf("expected unset on xdg-user-dirs backend to fail")
	}
	if !strings.Contains(res.Stderr, "user-dirs") {
		t.Errorf("expected stderr to mention user-dirs, got: %s", res.Stderr)
	}
}

func TestDefaultDirsEdgeCases(t *testing.T) {
	t.Parallel()
	home, xdgConfig, env := setupIsolatedUserDirs(t)
	userDirsPath := filepath.Join(xdgConfig, "user-dirs.dirs")

	// 1. Setting a non-existent dir without --mkdir succeeds with exists=false, created=false, and warns in text mode.
	missingDir := filepath.Join(home, "NotCreatedYet")
	setJSON := mustJSON[struct {
		Exists  bool `json:"exists"`
		Created bool `json:"created"`
	}](t, mustRunConf(t, []string{"--json", "default-dirs", "set", "documents", missingDir}, env...).Stdout)
	if setJSON.Exists || setJSON.Created {
		t.Fatalf("expected exists=false, created=false without --mkdir, got %+v", setJSON)
	}
	setText := mustRunConf(t, []string{"default-dirs", "set", "documents", missingDir}, env...)
	if !strings.Contains(setText.Stderr, "--mkdir") {
		t.Errorf("expected warning mentioning --mkdir on stderr, got %q", setText.Stderr)
	}

	// 2. Idempotent unset on an already-unset key exits 0 with removed=false and does not corrupt user-dirs.dirs.
	before, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	unsetJSON := mustJSON[struct {
		Removed bool `json:"removed"`
	}](t, mustRunConf(t, []string{"--json", "default-dirs", "unset", "pictures"}, env...).Stdout)
	if unsetJSON.Removed {
		t.Fatalf("expected removed=false for already-unset key")
	}
	unsetText := mustRunConf(t, []string{"default-dirs", "unset", "pictures"}, env...).Stdout
	if !strings.Contains(unsetText, "not configured") {
		t.Errorf("expected 'not configured' in text output, got %q", unsetText)
	}
	after, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("idempotent unset modified user-dirs.dirs")
	}

	// 3. Unknown directory key fails cleanly in JSON mode.
	badKey := runConf(t, []string{"--json", "default-dirs", "get", "bogus-dir"}, env...)
	assertCleanJSONError(t, badKey, 1, "")
}
