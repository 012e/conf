package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestDefaultDirsUserDirsRoundTrip(t *testing.T) {
	t.Parallel()

	xdgConfig, baseOpts := testkit.IsolatedConfigOpts(t)
	homeDir := t.TempDir()
	opts := testkit.ExtendEnv(baseOpts, testkit.WithEnv("HOME", homeDir))

	// Fresh state list returns 8 standard dirs with source == "default".
	fresh := testkit.MustJSON[[]domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "list"}, opts...).Stdout)
	if len(fresh) != 8 {
		t.Fatalf("fresh default-dirs count = %d, want 8", len(fresh))
	}
	for _, d := range fresh {
		if d.Source != "default" {
			t.Errorf("dir %s source = %q, want default", d.Key, d.Source)
		}
	}

	// Seed comment in user-dirs.dirs.
	userDirsPath := filepath.Join(xdgConfig, "user-dirs.dirs")
	if err := os.WriteFile(userDirsPath, []byte("# user-managed dirs\n"), 0o644); err != nil {
		t.Fatalf("seed user-dirs.dirs: %v", err)
	}

	// set download ~/dl --mkdir, get download (text & JSON).
	dlDir := filepath.Join(homeDir, "dl")
	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", "~/dl", "--mkdir"}, opts...)
	if fi, err := os.Stat(dlDir); err != nil || !fi.IsDir() {
		t.Fatalf("expected %s to be created as directory (err=%v)", dlDir, err)
	}
	getText := testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "get", "download"}, opts...).Stdout
	if !strings.Contains(getText, dlDir) {
		t.Errorf("get download text = %q, want %q", getText, dlDir)
	}
	getJSON := testkit.MustJSON[domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "get", "download"}, opts...).Stdout)
	if getJSON.Path != dlDir || !getJSON.Exists {
		t.Errorf("get download json = %+v, want Path=%s Exists=true", getJSON, dlDir)
	}

	// Disable dir with set templates ~.
	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "templates", "~"}, opts...)
	tpl := testkit.MustJSON[domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "get", "templates"}, opts...).Stdout)
	if !tpl.Disabled {
		t.Errorf("templates Disabled = false, want true (%+v)", tpl)
	}

	// --dry-run does not modify user-dirs.dirs or create dir.
	beforeDry, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatalf("read user-dirs before dry-run: %v", err)
	}
	dryTarget := filepath.Join(homeDir, "dry-music")
	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "--dry-run", "music", dryTarget, "--mkdir"}, opts...)
	afterDry, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatalf("read user-dirs after dry-run: %v", err)
	}
	if string(beforeDry) != string(afterDry) {
		t.Errorf("--dry-run modified user-dirs.dirs:\nbefore:\n%s\nafter:\n%s", beforeDry, afterDry)
	}
	if _, err := os.Stat(dryTarget); !os.IsNotExist(err) {
		t.Errorf("--dry-run created %s (err=%v)", dryTarget, err)
	}

	// unset download removes XDG_DOWNLOAD_DIR= while preserving comment.
	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "unset", "download"}, opts...)
	afterUnset, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatalf("read user-dirs after unset: %v", err)
	}
	content := string(afterUnset)
	if !strings.Contains(content, "# user-managed dirs") {
		t.Errorf("comment lost after unset:\n%s", content)
	}
	if strings.Contains(content, "XDG_DOWNLOAD_DIR=") {
		t.Errorf("XDG_DOWNLOAD_DIR= still present after unset:\n%s", content)
	}

	// [aliases.default_dirs] resolves alias.
	confDir := filepath.Join(xdgConfig, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir conf dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte("[aliases.default_dirs]\ndl = \"download\"\n"), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	aliasTarget := filepath.Join(homeDir, "alias-dl")
	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "dl", aliasTarget, "--mkdir"}, opts...)
	aliasGot := testkit.MustJSON[domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "get", "dl"}, opts...).Stdout)
	if aliasGot.Key != domain.UserDirDownload || aliasGot.Path != aliasTarget {
		t.Errorf("alias get dl = %+v, want Key=%s Path=%s", aliasGot, domain.UserDirDownload, aliasTarget)
	}
}
