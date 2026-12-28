package defaultdirs

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type stubBackend struct {
	entries map[string]domain.UserDir
	setCall []string
	unsetFn func(key string) (bool, error)
}

func (s *stubBackend) List() ([]domain.UserDir, error) {
	keys := domain.StandardUserDirKeys()
	out := make([]domain.UserDir, 0, len(keys))
	for _, k := range keys {
		d, err := s.Get(k)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *stubBackend) Get(key string) (domain.UserDir, error) {
	if d, ok := s.entries[key]; ok {
		return d, nil
	}
	return domain.UserDir{Key: key, Path: "/home/test", Source: "default", Disabled: true}, nil
}

func (s *stubBackend) Set(key, path string) error {
	s.setCall = []string{key, path}
	s.entries[key] = domain.UserDir{Key: key, Path: path, Exists: true, Source: "stub"}
	return nil
}

type stubManagerBackend struct {
	*stubBackend
	configured []string
}

func (s *stubManagerBackend) Unset(key string) (bool, error) {
	if s.unsetFn != nil {
		return s.unsetFn(key)
	}
	if _, ok := s.entries[key]; !ok {
		return false, nil
	}
	delete(s.entries, key)
	return true, nil
}

func (s *stubManagerBackend) ConfiguredKeys() ([]string, error) {
	return s.configured, nil
}

func newTestEnv(b domain.DefaultDirs, name string, cfg *config.Config) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	reg := registry.New[domain.DefaultDirs]("default-dirs")
	reg.Register(registry.Factory[domain.DefaultDirs]{
		Name:     name,
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stub") },
		New:      func() (domain.DefaultDirs, error) { return b, nil },
	})
	if cfg == nil {
		cfg = config.Default()
	}
	return &cli.Env{
		Config:      cfg,
		Stdout:      &out,
		Stderr:      &errBuf,
		ColorMode:   "never",
		DefaultDirs: reg,
	}, &out, &errBuf
}

func TestDefaultDirsCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dl := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}

	b := &stubManagerBackend{
		stubBackend: &stubBackend{
			entries: map[string]domain.UserDir{
				"DOWNLOAD": {Key: "DOWNLOAD", Path: dl, Exists: true, Source: filepath.Join(home, ".config/user-dirs.dirs")},
				"TEMPLATES": {Key: "TEMPLATES", Path: home, Exists: true, Disabled: true, Source: filepath.Join(home, ".config/user-dirs.dirs")},
			},
		},
		configured: []string{"DOWNLOAD", "TEMPLATES"},
	}

	t.Run("list text and json", func(t *testing.T) {
		env, out, _ := newTestEnv(b, "user-dirs", nil)
		cmd := New(env)
		cmd.SetArgs([]string{"list"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("list failed: %v", err)
		}
		if !strings.Contains(out.String(), "download") || !strings.Contains(out.String(), "~/Downloads") {
			t.Errorf("unexpected list output:\n%s", out.String())
		}

		envJSON, outJSON, _ := newTestEnv(b, "user-dirs", nil)
		envJSON.JSONOutput = true
		cmdJSON := New(envJSON)
		cmdJSON.SetArgs([]string{"list"})
		if err := cmdJSON.Execute(); err != nil {
			t.Fatalf("list --json failed: %v", err)
		}
		var dirs []domain.UserDir
		if err := json.Unmarshal(outJSON.Bytes(), &dirs); err != nil {
			t.Fatalf("decode list JSON: %v", err)
		}
		if len(dirs) != 8 {
			t.Fatalf("expected 8 dirs, got %d", len(dirs))
		}
	})

	t.Run("get resolves aliases and prints path", func(t *testing.T) {
		cfg := config.Default()
		cfg.Aliases["default_dirs"] = map[string]string{"dl_alias": "download"}
		env, out, _ := newTestEnv(b, "user-dirs", cfg)
		cmd := New(env)
		cmd.SetArgs([]string{"get", "dl_alias"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("get failed: %v", err)
		}
		if strings.TrimSpace(out.String()) != dl {
			t.Errorf("get output = %q, want %q", strings.TrimSpace(out.String()), dl)
		}
	})

	t.Run("set with mkdir, dry-run, and file rejection", func(t *testing.T) {
		target := filepath.Join(home, "NewDocs")
		env, out, _ := newTestEnv(b, "user-dirs", nil)
		cmd := New(env)
		cmd.SetArgs([]string{"set", "docs", "~/NewDocs", "--mkdir"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("set --mkdir failed: %v", err)
		}
		if info, err := os.Stat(target); err != nil || !info.IsDir() {
			t.Fatalf("expected %s to be created as directory", target)
		}
		if !strings.Contains(out.String(), target) {
			t.Errorf("unexpected set output: %s", out.String())
		}

		// Dry-run does not create directory or call Set.
		dryTarget := filepath.Join(home, "DryPics")
		b.setCall = nil
		envDry, _, _ := newTestEnv(b, "user-dirs", nil)
		envDry.JSONOutput = true
		cmdDry := New(envDry)
		cmdDry.SetArgs([]string{"set", "pics", dryTarget, "--mkdir", "--dry-run"})
		if err := cmdDry.Execute(); err != nil {
			t.Fatalf("set --dry-run failed: %v", err)
		}
		if _, err := os.Stat(dryTarget); !os.IsNotExist(err) {
			t.Fatalf("dry-run should not create directory %s", dryTarget)
		}
		if b.setCall != nil {
			t.Fatalf("dry-run should not call backend.Set")
		}

		// Missing dir without --mkdir warns on stderr.
		missingTarget := filepath.Join(home, "MissingVideos")
		envWarn, _, errBuf := newTestEnv(b, "user-dirs", nil)
		cmdWarn := New(envWarn)
		cmdWarn.SetArgs([]string{"set", "vids", missingTarget})
		if err := cmdWarn.Execute(); err != nil {
			t.Fatalf("set without --mkdir failed: %v", err)
		}
		if !strings.Contains(errBuf.String(), "--mkdir") {
			t.Errorf("expected warning mentioning --mkdir, got: %s", errBuf.String())
		}

		// Reject regular file.
		regFile := filepath.Join(home, "notadir")
		if err := os.WriteFile(regFile, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		envErr, _, _ := newTestEnv(b, "user-dirs", nil)
		cmdErr := New(envErr)
		cmdErr.SetArgs([]string{"set", "music", regFile})
		if err := cmdErr.Execute(); err == nil {
			t.Fatalf("expected error when target is a regular file")
		}
	})

	t.Run("unset and non-manager backend error", func(t *testing.T) {
		envDry, outDry, _ := newTestEnv(b, "user-dirs", nil)
		cmdDry := New(envDry)
		cmdDry.SetArgs([]string{"unset", "download", "--dry-run"})
		if err := cmdDry.Execute(); err != nil {
			t.Fatalf("unset --dry-run failed: %v", err)
		}
		if !strings.Contains(outDry.String(), "dry-run") {
			t.Errorf("expected dry-run output, got: %s", outDry.String())
		}

		env, out, _ := newTestEnv(b, "user-dirs", nil)
		cmd := New(env)
		cmd.SetArgs([]string{"unset", "download"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unset failed: %v", err)
		}
		if !strings.Contains(out.String(), "removed") {
			t.Errorf("expected removed message, got: %s", out.String())
		}

		nonMgr := &stubBackend{entries: map[string]domain.UserDir{}}
		envNonMgr, _, _ := newTestEnv(nonMgr, "xdg-user-dirs", nil)
		cmdNonMgr := New(envNonMgr)
		cmdNonMgr.SetArgs([]string{"unset", "download"})
		err := cmdNonMgr.Execute()
		if err == nil || !strings.Contains(err.Error(), "user-dirs") {
			t.Fatalf("expected error mentioning user-dirs, got: %v", err)
		}
	})

	t.Run("completions", func(t *testing.T) {
		comps, _ := completeDirKey(nil, nil, "do")
		if len(comps) != 2 {
			t.Fatalf("expected download and documents completions, got %v", comps)
		}

		_, dirDirective := completeSet(nil, []string{"download"}, "")
		if dirDirective != cobra.ShellCompDirectiveFilterDirs {
			t.Fatalf("expected ShellCompDirectiveFilterDirs, got %v", dirDirective)
		}

		unsetCompFn := completeUnset(func() (domain.DefaultDirs, string, error) { return b, "user-dirs", nil })
		unsetComps, _ := unsetCompFn(nil, nil, "")
		if len(unsetComps) != 2 || !strings.Contains(unsetComps[0], "download") {
			t.Fatalf("unexpected unset completions: %v", unsetComps)
		}
	})
}
