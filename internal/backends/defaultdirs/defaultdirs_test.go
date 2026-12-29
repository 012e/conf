package defaultdirs

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/execx"
)

func testEnv(home, configHome string) xdgEnv {
	return xdgEnv{
		getenv: func(key string) string {
			if key == "XDG_CONFIG_HOME" {
				return configHome
			}
			return ""
		},
		userHomeDir: func() (string, error) {
			return home, nil
		},
	}
}

func TestParseAndFormatUserDirs(t *testing.T) {
	t.Parallel()
	raw := `# User dirs managed by test
# Another comment

XDG_DOWNLOAD_DIR="$HOME/Downloads"
XDG_DOCUMENTS_DIR="$HOME/My Docs"
XDG_MUSIC_DIR="/mnt/media/Music"
XDG_PICTURES_DIR="$HOME/\"Pics\" \$1\\a"
# Duplicate overrides earlier value:
XDG_DOWNLOAD_DIR="$HOME/dl"
UNKNOWN_VAR="keep-me"
`
	f := parseUserDirs([]byte(raw))
	if got := f.entries["DOWNLOAD"]; got != "$HOME/dl" {
		t.Fatalf("DOWNLOAD = %q, want $HOME/dl", got)
	}
	if got := f.entries["DOCUMENTS"]; got != "$HOME/My Docs" {
		t.Fatalf("DOCUMENTS = %q, want $HOME/My Docs", got)
	}
	if got := f.entries["MUSIC"]; got != "/mnt/media/Music" {
		t.Fatalf("MUSIC = %q, want /mnt/media/Music", got)
	}

	home := "/home/alice"
	p, err := expandUserDirValue(f.entries["PICTURES"], home)
	if err != nil {
		t.Fatalf("expandUserDirValue failed: %v", err)
	}
	wantPics := filepath.Join(home, `"Pics" $1\a`)
	if p != wantPics {
		t.Fatalf("expanded PICTURES = %q, want %q", p, wantPics)
	}

	// Round-trip special characters under $HOME.
	quoted := formatUserDirQuoted(wantPics, home)
	f.set("PICTURES", quoted)
	encoded := f.encode()
	f2 := parseUserDirs(encoded)
	p2, err := expandUserDirValue(f2.entries["PICTURES"], home)
	if err != nil {
		t.Fatalf("round-trip expand failed: %v", err)
	}
	if p2 != wantPics {
		t.Fatalf("round-trip PICTURES = %q, want %q", p2, wantPics)
	}

	// Preserves comments and unknown vars, deduplicates DOWNLOAD.
	text := string(encoded)
	if !strings.Contains(text, "# User dirs managed by test") || !strings.Contains(text, `UNKNOWN_VAR="keep-me"`) {
		t.Fatalf("comments or unknown vars lost:\n%s", text)
	}
}

func TestUserDirsBackendLifecycle(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cfgHome := t.TempDir()
	env := testEnv(home, cfgHome)

	b := &userDirsBackend{env: env}

	// 1. Missing user-dirs.dirs falls back to defaults.
	list, err := b.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 8 {
		t.Fatalf("expected 8 dirs, got %d", len(list))
	}
	for _, d := range list {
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

	// 2. Seed comment and set entries.
	userDirsPath := filepath.Join(cfgHome, "user-dirs.dirs")
	if err := os.WriteFile(userDirsPath, []byte("# keep this comment\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dlDir := filepath.Join(home, "dl")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.Set("download", dlDir); err != nil {
		t.Fatalf("Set download failed: %v", err)
	}

	gotDL, err := b.Get("DOWNLOAD")
	if err != nil {
		t.Fatalf("Get DOWNLOAD failed: %v", err)
	}
	if gotDL.Path != dlDir || !gotDL.Exists || gotDL.Disabled || gotDL.Source != userDirsPath || gotDL.Raw != "$HOME/dl" {
		t.Fatalf("unexpected Get DOWNLOAD: %+v", gotDL)
	}

	// 3. Set outside $HOME and disable via $HOME.
	extDir := t.TempDir()
	if err := b.Set("videos", extDir); err != nil {
		t.Fatalf("Set videos failed: %v", err)
	}
	gotVid, err := b.Get("VIDEOS")
	if err != nil {
		t.Fatalf("Get VIDEOS failed: %v", err)
	}
	if gotVid.Path != extDir || gotVid.Raw != extDir || gotVid.Disabled || !gotVid.Exists {
		t.Fatalf("unexpected Get VIDEOS: %+v", gotVid)
	}

	if err := b.Set("templates", home); err != nil {
		t.Fatalf("Set templates to home failed: %v", err)
	}
	gotTpl, err := b.Get("TEMPLATES")
	if err != nil {
		t.Fatalf("Get TEMPLATES failed: %v", err)
	}
	if !gotTpl.Disabled || gotTpl.Raw != "$HOME" || gotTpl.Source != userDirsPath {
		t.Fatalf("unexpected disabled TEMPLATES: %+v", gotTpl)
	}

	// 4. ConfiguredKeys returns canonical order.
	configured, err := b.ConfiguredKeys()
	if err != nil {
		t.Fatalf("ConfiguredKeys failed: %v", err)
	}
	wantConfigured := []string{"DOWNLOAD", "TEMPLATES", "VIDEOS"}
	if !reflect.DeepEqual(configured, wantConfigured) {
		t.Fatalf("ConfiguredKeys = %v, want %v", configured, wantConfigured)
	}

	// 5. Update in place and Unset preserves comments.
	if err := b.Set("download", filepath.Join(home, "Downloads")); err != nil {
		t.Fatalf("update download failed: %v", err)
	}
	removed, err := b.Unset("download")
	if err != nil || !removed {
		t.Fatalf("Unset download = (%v, %v), want (true, nil)", removed, err)
	}
	removedAgain, err := b.Unset("download")
	if err != nil || removedAgain {
		t.Fatalf("Unset missing key = (%v, %v), want (false, nil)", removedAgain, err)
	}

	rawAfter, err := os.ReadFile(userDirsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAfter), "# keep this comment") {
		t.Errorf("comment lost:\n%s", string(rawAfter))
	}
	if strings.Contains(string(rawAfter), "XDG_DOWNLOAD_DIR=") {
		t.Errorf("XDG_DOWNLOAD_DIR should have been removed:\n%s", string(rawAfter))
	}

	// 6. Validation errors.
	if err := b.Set("BOGUS", dlDir); err == nil {
		t.Errorf("expected error for invalid key")
	}
	if err := b.Set("DOWNLOAD", "relative/path"); err == nil {
		t.Errorf("expected error for relative path")
	}
}

func TestUserDirsFactoryProbe(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cfgHome := t.TempDir()
	f := userDirsFactoryWithEnv(testEnv(home, cfgHome))
	res := f.Probe()
	if !res.OK {
		t.Fatalf("expected Probe OK, got Fail: %s", res.Reason)
	}

	// Fails if user-dirs.dirs is a directory.
	if err := os.MkdirAll(filepath.Join(cfgHome, "user-dirs.dirs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := f.Probe(); res.OK {
		t.Fatalf("expected Probe Fail when user-dirs.dirs is a directory")
	}

	// Fails if config dir is read-only.
	roDir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
	roFactory := userDirsFactoryWithEnv(testEnv(home, roDir))
	if res := roFactory.Probe(); res.OK {
		t.Fatalf("expected Probe Fail on read-only config dir")
	}
}

type fakeRunner struct {
	bins  map[string]string
	calls [][]string
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(file string) (string, error) {
	if p, ok := f.bins[file]; ok {
		return p, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if f.runFn != nil {
		return f.runFn(name, args...)
	}
	return "", nil
}

func (f *fakeRunner) RunEnv(_ []string, name string, args ...string) (string, error) {
	return f.Run(name, args...)
}

func (f *fakeRunner) RunStdin(_ string, name string, args ...string) (string, error) {
	return f.Run(name, args...)
}

var _ execx.Runner = (*fakeRunner)(nil)

func TestXdgUserDirsBackend(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dlDir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("probe requires both binaries", func(t *testing.T) {
		t.Parallel()
		r1 := &fakeRunner{bins: map[string]string{"xdg-user-dir": "/usr/bin/xdg-user-dir"}}
		if res := xdgUserDirsFactoryWithEnv(r1, testEnv(home, t.TempDir())).Probe(); res.OK {
			t.Fatalf("expected Probe Fail when xdg-user-dirs-update is missing")
		}

		r2 := &fakeRunner{bins: map[string]string{"xdg-user-dirs-update": "/usr/bin/xdg-user-dirs-update"}}
		if res := xdgUserDirsFactoryWithEnv(r2, testEnv(home, t.TempDir())).Probe(); res.OK {
			t.Fatalf("expected Probe Fail when xdg-user-dir is missing")
		}

		r3 := &fakeRunner{bins: map[string]string{
			"xdg-user-dir":         "/usr/bin/xdg-user-dir",
			"xdg-user-dirs-update": "/usr/bin/xdg-user-dirs-update",
		}}
		if res := xdgUserDirsFactoryWithEnv(r3, testEnv(home, t.TempDir())).Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got Fail: %s", res.Reason)
		}
	})

	t.Run("get list set and no DefaultDirsManager", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{
			bins: map[string]string{
				"xdg-user-dir":         "/usr/bin/xdg-user-dir",
				"xdg-user-dirs-update": "/usr/bin/xdg-user-dirs-update",
			},
			runFn: func(name string, args ...string) (string, error) {
				if name == "xdg-user-dir" && len(args) == 1 {
					if args[0] == "DOWNLOAD" {
						return dlDir + "\n", nil
					}
					return home + "\n", nil
				}
				return "", nil
			},
		}
		fac := xdgUserDirsFactoryWithEnv(r, testEnv(home, t.TempDir()))
		b, err := fac.New()
		if err != nil {
			t.Fatalf("New failed: %v", err)
		}
		if _, ok := b.(domain.DefaultDirsManager); ok {
			t.Fatalf("xdg-user-dirs backend must NOT implement domain.DefaultDirsManager")
		}

		got, err := b.Get("download")
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}
		if got.Path != dlDir || !got.Exists || got.Disabled || got.Raw != "$HOME/Downloads" || got.Source != "xdg-user-dir" {
			t.Fatalf("unexpected Get result: %+v", got)
		}

		list, err := b.List()
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if len(list) != 8 {
			t.Fatalf("expected 8 entries, got %d", len(list))
		}

		if err := b.Set("download", dlDir); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		lastCall := r.calls[len(r.calls)-1]
		wantCall := []string{"xdg-user-dirs-update", "--set", "DOWNLOAD", dlDir}
		if !reflect.DeepEqual(lastCall, wantCall) {
			t.Fatalf("last call = %v, want %v", lastCall, wantCall)
		}
	})
}
