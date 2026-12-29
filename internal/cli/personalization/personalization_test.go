package personalization_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/personalization"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type stubBG struct {
	state    domain.BackgroundState
	lastOpts domain.BackgroundSetOptions
	restored bool
	setCalls int
}

func (s *stubBG) GetBackground() (domain.BackgroundState, error) { return s.state, nil }
func (s *stubBG) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	s.setCalls++
	s.lastOpts = opts
	s.state = domain.BackgroundState{
		Backend: "stub-bg",
		Entries: []domain.BackgroundEntry{{Output: opts.Output, Path: opts.Path, Color: opts.Color, Mode: opts.Mode}},
	}
	return s.state, nil
}
func (s *stubBG) RestoreBackground() (domain.BackgroundState, error) {
	s.restored = true
	return s.state, nil
}

type stubCursor struct {
	state    domain.CursorState
	themes   []domain.CursorTheme
	lastOpts domain.CursorSetOptions
	setCalls int
}

func (s *stubCursor) GetCursor() (domain.CursorState, error) { return s.state, nil }
func (s *stubCursor) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	s.setCalls++
	s.lastOpts = opts
	if opts.Theme != "" {
		s.state.Theme = opts.Theme
	}
	if opts.Size > 0 {
		s.state.Size = opts.Size
	}
	s.state.Consistent = true
	return s.state, nil
}
func (s *stubCursor) ListCursorThemes() ([]domain.CursorTheme, error) { return s.themes, nil }

func newTestEnv(cfg *config.Config, bg *stubBG, cur *stubCursor) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	bgReg := registry.New[domain.Background](domain.DomainBackground)
	bgReg.Register(registry.Factory[domain.Background]{
		Name:     "stub-bg",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (domain.Background, error) { return bg, nil },
	})
	curReg := registry.New[domain.Cursor](domain.DomainCursor)
	curReg.Register(registry.Factory[domain.Cursor]{
		Name:     "stub-cur",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (domain.Cursor, error) { return cur, nil },
	})
	if cfg == nil {
		cfg = config.Default()
	}
	env := &cli.Env{
		Config:     cfg,
		Stdout:     &out,
		Stderr:     &errBuf,
		ColorMode:  "never",
		Background: bgReg,
		Cursor:     curReg,
	}
	return env, &out, &errBuf
}

func TestBackgroundCommands(t *testing.T) {
	img := filepath.Join(t.TempDir(), "wall.png")
	if err := os.WriteFile(img, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Aliases[config.AliasBackgrounds] = map[string]string{"nord": img}
	cfg.Defaults[config.DefaultBackgroundMode] = "fit"

	bg := &stubBG{}
	cur := &stubCursor{}
	env, out, _ := newTestEnv(cfg, bg, cur)

	// Dry-run does not call SetBackground.
	env.JSONOutput = true
	cmd := personalization.New(env)
	cmd.SetArgs([]string{"background", "set", "nord", "--bg-color", "#abc", "--dry-run"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if bg.setCalls != 0 {
		t.Fatalf("expected 0 SetBackground calls on dry-run, got %d", bg.setCalls)
	}
	var dry struct {
		DryRun  bool                     `json:"dry_run"`
		Entries []domain.BackgroundEntry `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || len(dry.Entries) != 1 || dry.Entries[0].Path != img || dry.Entries[0].Mode != domain.BackgroundModeFit || dry.Entries[0].Color != "#aabbcc" {
		t.Errorf("unexpected dry-run JSON: %+v", dry)
	}

	// Real set.
	out.Reset()
	cmd = personalization.New(env)
	cmd.SetArgs([]string{"background", "set", "nord", "--mode", "center", "--no-save"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if bg.setCalls != 1 || bg.lastOpts.Mode != domain.BackgroundModeCenter || bg.lastOpts.Save {
		t.Errorf("unexpected SetBackground opts: calls=%d opts=%+v", bg.setCalls, bg.lastOpts)
	}

	// Restore.
	out.Reset()
	cmd = personalization.New(env)
	cmd.SetArgs([]string{"background", "restore"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if !bg.restored {
		t.Error("expected RestoreBackground called")
	}

	// Validation errors.
	for _, bad := range [][]string{
		{"background", "set"},
		{"background", "set", "--bg-color", "nope"},
		{"background", "set", img, "--mode", "bogus"},
	} {
		cmd = personalization.New(env)
		cmd.SetArgs(bad)
		err := cmd.Execute()
		if err == nil || !strings.HasPrefix(err.Error(), "invalid argument: ") {
			t.Errorf("expected invalid argument error for %v, got: %v", bad, err)
		}
	}
}

func TestCursorCommands(t *testing.T) {
	cfg := config.Default()
	cfg.Aliases[config.AliasCursors] = map[string]string{"bibata": "Bibata-Modern-Classic"}

	bg := &stubBG{}
	cur := &stubCursor{
		state: domain.CursorState{Backend: "stub-cur", Theme: "Adwaita", Size: 24, Consistent: true},
		themes: []domain.CursorTheme{
			{Name: "Adwaita", Description: "Default", Path: "/usr/share/icons/Adwaita", Active: true},
			{Name: "Bibata-Modern-Classic", Description: "Material", Path: "/usr/share/icons/Bibata-Modern-Classic"},
		},
	}
	env, out, _ := newTestEnv(cfg, bg, cur)

	// List filter in JSON.
	env.JSONOutput = true
	cmd := personalization.New(env)
	cmd.SetArgs([]string{"cursor", "list", "bibata"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var listed []domain.CursorTheme
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != "Bibata-Modern-Classic" {
		t.Errorf("unexpected filtered themes: %+v", listed)
	}

	// Set via alias + --size.
	out.Reset()
	cmd = personalization.New(env)
	cmd.SetArgs([]string{"cursor", "set", "bibata", "--size", "32"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if cur.lastOpts.Theme != "Bibata-Modern-Classic" || cur.lastOpts.Size != 32 {
		t.Errorf("unexpected SetCursor opts: %+v", cur.lastOpts)
	}

	// Unknown theme fails without --force, succeeds with --force.
	cmd = personalization.New(env)
	cmd.SetArgs([]string{"cursor", "set", "MissingTheme"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected theme not found error, got: %v", err)
	}
	out.Reset()
	cmd = personalization.New(env)
	cmd.SetArgs([]string{"cursor", "set", "MissingTheme", "--force"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected --force to succeed: %v", err)
	}

	// Usage errors.
	for _, bad := range [][]string{
		{"cursor", "set"},
		{"cursor", "set", "--size", "0"},
		{"cursor", "set", "--size", "999"},
	} {
		cmd = personalization.New(env)
		cmd.SetArgs(bad)
		err := cmd.Execute()
		if err == nil || !strings.HasPrefix(err.Error(), "invalid argument: ") {
			t.Errorf("expected invalid argument error for %v, got: %v", bad, err)
		}
	}
}
