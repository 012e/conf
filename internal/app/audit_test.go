package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/audit"
	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

func newAuditTestApp(t *testing.T, auditPath string, includeReads bool) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	cfg := config.Default()
	cfg.Audit.Enabled = true
	cfg.Audit.Path = auditPath
	cfg.Audit.IncludeReads = includeReads
	cfg.Audit.MaxEntries = 100

	var out, errBuf bytes.Buffer
	a := New(cfg, filepath.Join(t.TempDir(), "config.toml"), nil, &out, &errBuf)
	a.ColorMode = "never"

	audioReg := registry.New[domain.Audio]("audio")
	audioReg.Register(registry.Factory[domain.Audio]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Audio, error) {
			return stubAudioNoSwitch{status: domain.AudioStatus{Backend: "wpctl", Volume: 55}}, nil
		},
	})
	a.Audio = audioReg

	pointerReg := registry.New[domain.Pointer]("pointer")
	pointerReg.Register(registry.Factory[domain.Pointer]{
		Name:     "xinput",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New:      func() (domain.Pointer, error) { return stubPointer{}, nil },
	})
	a.Pointer = pointerReg

	defaultDirsReg := registry.New[domain.DefaultDirs]("default-dirs")
	defaultDirsReg.Register(registry.Factory[domain.DefaultDirs]{
		Name:     "user-dirs",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New:      func() (domain.DefaultDirs, error) { return stubDefaultDirs{}, nil },
	})
	a.DefaultDirs = defaultDirsReg

	return a, &out, &errBuf
}

type stubPointer struct{}

func (stubPointer) ListDevices() ([]domain.InputDevice, error) { return nil, nil }
func (stubPointer) GetProperty(query, prop string) (domain.InputDevice, string, string, error) {
	return domain.InputDevice{ID: "1", Name: query}, prop, "0", nil
}
func (stubPointer) SetProperty(query, prop, val string) (domain.InputDevice, string, string, error) {
	return domain.InputDevice{ID: "1", Name: query}, prop, val, nil
}
func (stubPointer) ToggleProperty(query, prop string) (domain.InputDevice, string, string, error) {
	return domain.InputDevice{ID: "1", Name: query}, prop, "1", nil
}

type stubDefaultDirs struct{}

func (stubDefaultDirs) List() ([]domain.UserDir, error)       { return nil, nil }
func (stubDefaultDirs) Get(string) (domain.UserDir, error)    { return domain.UserDir{}, nil }
func (stubDefaultDirs) Set(string, string) error              { return nil }
func (stubDefaultDirs) ConfiguredKeys() ([]string, error)     { return nil, nil }
func (stubDefaultDirs) Unset(string) (bool, error)            { return true, nil }

func TestExecuteAuditLoggingAndFiltering(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	a, out, errBuf := newAuditTestApp(t, auditPath, false)

	// 1. Read-only command is NOT logged when include_reads=false.
	if code := a.Execute([]string{"audio", "volume", "get"}); code != 0 {
		t.Fatalf("audio volume get exited %d: %s", code, errBuf.String())
	}
	entries, err := audit.NewStore(auditPath, 0).Read(audit.Query{})
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected 0 entries after read-only command, got %d (err=%v)", len(entries), err)
	}

	// 2. Mutating command with AllowNegativeArgs records raw args and detected backend.
	out.Reset()
	errBuf.Reset()
	if code := a.Execute([]string{"input", "pointer", "prop", "set", "touchpad", "libinput Accel Speed", "-0.5"}); code != 0 {
		t.Fatalf("pointer prop set -0.5 exited %d: %s", code, errBuf.String())
	}

	// 3. Dry-run mutating command is NOT logged when include_reads=false.
	tmpTarget := filepath.Join(t.TempDir(), "dl")
	if code := a.Execute([]string{"default-dirs", "set", "download", tmpTarget, "--dry-run"}); code != 0 {
		t.Fatalf("default-dirs set --dry-run exited %d: %s", code, errBuf.String())
	}

	// 4. Failed mutating command records error status and exit code 1.
	a.Audio = registry.New[domain.Audio]("audio")
	a.Audio.Register(registry.Factory[domain.Audio]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New:      func() (domain.Audio, error) { return nil, errors.New("daemon unavailable") },
	})
	errBuf.Reset()
	if code := a.Execute([]string{"audio", "mute", "toggle"}); code != 1 {
		t.Fatalf("failed audio mute toggle exited %d, want 1", code)
	}

	// 5. Usage error on mutating command (too many args) records exit code 2.
	if code := a.Execute([]string{"audio", "mute", "on", "extra"}); code != 2 {
		t.Fatalf("audio mute on extra exited %d, want 2", code)
	}

	// 6. Audit, help, --help, completion are never logged even with include_reads=true.
	a.Config.Audit.IncludeReads = true
	for _, skipArgs := range [][]string{
		{"audit", "path"},
		{"audit", "list"},
		{"help"},
		{"audio", "--help"},
		{"completion", "bash"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := a.Execute(skipArgs); code != 0 {
			t.Fatalf("Execute(%v) exited %d: %s", skipArgs, code, errBuf.String())
		}
	}

	entries, err = audit.NewStore(auditPath, 0).Read(audit.Query{})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 audit entries, got %d: %+v", len(entries), entries)
	}

	if entries[0].Command != "input pointer prop set" || entries[0].Domain != "pointer" || entries[0].Backend != "xinput" || !entries[0].Mutating || entries[0].Status != "ok" || entries[0].ExitCode != 0 {
		t.Errorf("unexpected entry 0: %+v", entries[0])
	}
	if !slices.Equal(entries[0].Args, []string{"input", "pointer", "prop", "set", "touchpad", "libinput Accel Speed", "-0.5"}) {
		t.Errorf("unexpected entry 0 args: %v", entries[0].Args)
	}
	if entries[1].Command != "audio mute toggle" || entries[1].Domain != "audio" || entries[1].Backend != "" || entries[1].Status != "error" || entries[1].ExitCode != 1 || !strings.Contains(entries[1].Error, "daemon unavailable") {
		t.Errorf("unexpected entry 1: %+v", entries[1])
	}
	if entries[2].Command != "audio mute on" || entries[2].Domain != "audio" || entries[2].Status != "error" || entries[2].ExitCode != 2 {
		t.Errorf("unexpected entry 2: %+v", entries[2])
	}
}

func TestExecuteAuditIncludeReadsDisabledAndUnwritable(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	a, out, errBuf := newAuditTestApp(t, auditPath, true)

	if code := a.Execute([]string{"audio", "volume", "get"}); code != 0 {
		t.Fatalf("audio volume get exited %d: %s", code, errBuf.String())
	}
	if code := a.Execute([]string{"default-dirs", "set", "download", filepath.Join(t.TempDir(), "dl"), "--dry-run"}); code != 0 {
		t.Fatalf("dry-run exited %d: %s", code, errBuf.String())
	}

	entries, err := audit.NewStore(auditPath, 0).Read(audit.Query{})
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 entries with include_reads=true, got %d (err=%v)", len(entries), err)
	}
	if entries[0].Mutating {
		t.Errorf("expected audio volume get Mutating=false")
	}
	if entries[1].Mutating {
		t.Errorf("expected --dry-run Mutating=false")
	}

	// Disabled audit writes nothing.
	disabledPath := filepath.Join(t.TempDir(), "disabled.jsonl")
	a.Config.Audit.Path = disabledPath
	a.Config.Audit.Enabled = false
	if code := a.Execute([]string{"audio", "volume", "set", "50%"}); code != 0 {
		t.Fatalf("audio volume set exited %d: %s", code, errBuf.String())
	}
	if _, err := os.Stat(disabledPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no audit file when disabled, got err=%v", err)
	}

	// Unwritable audit path does not break command exit code or --json stdout.
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Config.Audit.Enabled = true
	a.Config.Audit.Path = filepath.Join(blockingFile, "audit.jsonl")
	a.JSONOutput = true
	out.Reset()
	errBuf.Reset()
	if code := a.Execute([]string{"--json", "audio", "volume", "set", "50%"}); code != 0 {
		t.Fatalf("expected exit 0 even when audit write fails, got %d (stderr: %s)", code, errBuf.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("expected clean JSON stdout when audit write fails, got %q (%v)", out.String(), err)
	}
	if errBuf.Len() != 0 {
		t.Errorf("expected no warning on stderr in --json mode, got %q", errBuf.String())
	}
}

func TestAuditSubcommands(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	a, out, errBuf := newAuditTestApp(t, auditPath, false)

	// path (text + JSON)
	if code := a.Execute([]string{"audit", "path"}); code != 0 {
		t.Fatalf("audit path exited %d: %s", code, errBuf.String())
	}
	if strings.TrimSpace(out.String()) != auditPath {
		t.Errorf("audit path = %q, want %q", strings.TrimSpace(out.String()), auditPath)
	}
	out.Reset()
	if code := a.Execute([]string{"--json", "audit", "path"}); code != 0 {
		t.Fatalf("audit path --json exited %d: %s", code, errBuf.String())
	}
	var pathPayload struct {
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.Unmarshal(out.Bytes(), &pathPayload); err != nil {
		t.Fatalf("decode audit path json: %v", err)
	}
	if pathPayload.Path != auditPath || !pathPayload.Enabled {
		t.Errorf("unexpected audit path json: %+v", pathPayload)
	}

	// Empty list (text + JSON)
	a.JSONOutput = false
	out.Reset()
	if code := a.Execute([]string{"audit", "list"}); code != 0 {
		t.Fatalf("audit list exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "no audit entries") {
		t.Errorf("unexpected empty audit list output: %q", out.String())
	}
	out.Reset()
	if code := a.Execute([]string{"--json", "audit", "list"}); code != 0 {
		t.Fatalf("audit list --json exited %d: %s", code, errBuf.String())
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("expected [] for empty audit list --json, got %q", out.String())
	}

	// Seed entries via Execute
	if code := a.Execute([]string{"audio", "volume", "set", "40%"}); code != 0 {
		t.Fatalf("audio volume set exited %d", code)
	}
	if code := a.Execute([]string{"input", "pointer", "prop", "set", "touchpad", "libinput Accel Speed", "-0.5"}); code != 0 {
		t.Fatalf("pointer prop set exited %d", code)
	}

	// Text table
	a.JSONOutput = false
	out.Reset()
	if code := a.Execute([]string{"audit", "list"}); code != 0 {
		t.Fatalf("audit list exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "COMMAND") || !strings.Contains(out.String(), "audio volume set") || !strings.Contains(out.String(), "input pointer prop set") {
		t.Errorf("unexpected audit list table:\n%s", out.String())
	}

	// Filtered JSON + --oldest
	out.Reset()
	if code := a.Execute([]string{"--json", "audit", "list", "--domain", "audio", "--since", "1h", "--oldest"}); code != 0 {
		t.Fatalf("audit list filtered exited %d: %s", code, errBuf.String())
	}
	var filtered []audit.Entry
	if err := json.Unmarshal(out.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered json: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Command != "audio volume set" {
		t.Errorf("unexpected filtered entries: %+v", filtered)
	}

	// Usage errors exit 2
	for _, bad := range [][]string{
		{"audit", "list", "--status", "bogus"},
		{"audit", "list", "--limit", "-1"},
		{"audit", "list", "--since", "invalid"},
	} {
		errBuf.Reset()
		if code := a.Execute(bad); code != 2 {
			t.Errorf("Execute(%v) exited %d, want 2 (stderr: %s)", bad, code, errBuf.String())
		}
	}

	// clear (JSON + empty text)
	out.Reset()
	if code := a.Execute([]string{"--json", "audit", "clear"}); code != 0 {
		t.Fatalf("audit clear --json exited %d: %s", code, errBuf.String())
	}
	var clearPayload struct {
		Path    string `json:"path"`
		Cleared int    `json:"cleared"`
	}
	if err := json.Unmarshal(out.Bytes(), &clearPayload); err != nil {
		t.Fatalf("decode clear json: %v", err)
	}
	if clearPayload.Cleared != 2 || clearPayload.Path != auditPath {
		t.Errorf("unexpected clear payload: %+v", clearPayload)
	}
	a.JSONOutput = false
	out.Reset()
	if code := a.Execute([]string{"audit", "clear"}); code != 0 {
		t.Fatalf("second audit clear exited %d", code)
	}
	if !strings.Contains(out.String(), "already empty") {
		t.Errorf("unexpected empty clear output: %q", out.String())
	}
}

func TestMutatingCommandAnnotationsComplete(t *testing.T) {
	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	root := a.NewRootCmd()

	var got []string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cli.IsMutatingCommand(cmd) {
			got = append(got, strings.TrimPrefix(cmd.CommandPath(), "conf "))
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(root)
	slices.Sort(got)

	want := []string{
		"audio input set",
		"audio mute off",
		"audio mute on",
		"audio mute toggle",
		"audio output set",
		"audio volume down",
		"audio volume set",
		"audio volume up",
		"bluetooth power off",
		"bluetooth power on",
		"bluetooth power toggle",
		"config init",
		"default-apps mime set",
		"default-apps mime unset",
		"default-apps set",
		"default-apps unset",
		"default-dirs set",
		"default-dirs unset",
		"display brightness down",
		"display brightness set",
		"display brightness up",
		"display profile apply",
		"display profile auto",
		"display profile remove",
		"display profile save",
		"input keyboard layout set",
		"input keyboard options add",
		"input keyboard options clear",
		"input keyboard options remove",
		"input keyboard options set",
		"input keyboard options toggle",
		"input keyboard repeat set",
		"input pointer prop set",
		"input pointer prop toggle",
		"input pointer touchpad off",
		"input pointer touchpad on",
		"input pointer touchpad toggle",
		"notify close",
		"notify pause off",
		"notify pause on",
		"notify pause toggle",
		"personalization background restore",
		"personalization background set",
		"personalization cursor set",
		"power profile set",
		"session idle off",
		"session idle on",
		"session idle set",
		"session idle toggle",
		"session screensaver off",
		"session screensaver on",
		"session screensaver set",
		"session screensaver toggle",
	}
	if cmd, _, err := root.Find([]string{"display", "brightness", "up"}); err == nil && cmd != nil && cmd.Name() == "up" {
		if !slices.Contains(want, "display brightness up") {
			want = append(want, "display brightness up", "display brightness down")
		}
	}
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Fatalf("mutating commands mismatch:\ngot:  %v\nwant: %v", got, want)
	}
}
