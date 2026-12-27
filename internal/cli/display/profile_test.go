package display

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeDisplay struct {
	status    domain.DisplayStatus
	lastApply domain.DisplayApplyOptions
	lastAuto  domain.DisplayApplyOptions
}

func (f *fakeDisplay) Status() (domain.DisplayStatus, error)       { return f.status, nil }
func (f *fakeDisplay) ListOutputs() ([]domain.DisplayOutput, error) { return f.status.Outputs, nil }
func (f *fakeDisplay) ListProfiles() ([]string, error)              { return nil, nil }
func (f *fakeDisplay) DetectedProfiles(bool) ([]string, error)      { return nil, nil }
func (f *fakeDisplay) ApplyProfile(prof string, opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	f.lastApply = opts
	return domain.DisplayApplyResult{Profile: prof, Changed: true}, nil
}
func (f *fakeDisplay) AutoProfile(opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	f.lastAuto = opts
	return domain.DisplayApplyResult{Profile: "desk", Changed: true}, nil
}
func (f *fakeDisplay) SaveProfile(string, bool, bool) error { return nil }
func (f *fakeDisplay) RemoveProfile(string) error           { return nil }

func newTestEnv(f *fakeDisplay) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Display]("display")
	reg.Register(registry.Factory[domain.Display]{
		Name:     "fake-display",
		Priority: 10,
		New:      func() (domain.Display, error) { return f, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Display:   reg,
	}
	return env, &stdout, &stderr
}

func TestParseSkipOptions(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "empty", raw: "", want: nil},
		{name: "whitespace only", raw: " ,  , ", want: nil},
		{name: "single", raw: "mode", want: []string{"mode"}},
		{name: "trims and drops empties", raw: "mode, rate , , pos,", want: []string{"mode", "rate", "pos"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSkipOptions(tc.raw); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseSkipOptions(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestProfileSkipOptionsNormalized(t *testing.T) {
	fd := &fakeDisplay{}
	env, _, _ := newTestEnv(fd)
	cmd := New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	cmd.SetArgs([]string{"profile", "apply", "desk", "--skip-options", "mode, rate , ,"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("profile apply error: %v", err)
	}
	want := []string{"mode", "rate"}
	if !reflect.DeepEqual(fd.lastApply.Skip, want) {
		t.Fatalf("apply Skip = %#v, want %#v", fd.lastApply.Skip, want)
	}

	cmd.SetArgs([]string{"profile", "auto", "--skip-options", " , crtc, pos,"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("profile auto error: %v", err)
	}
	wantAuto := []string{"crtc", "pos"}
	if !reflect.DeepEqual(fd.lastAuto.Skip, wantAuto) {
		t.Fatalf("auto Skip = %#v, want %#v", fd.lastAuto.Skip, wantAuto)
	}
}

func TestDisplayStatusWarningsUnderJSON(t *testing.T) {
	fd := &fakeDisplay{
		status: domain.DisplayStatus{
			Backend:  "fake-display",
			Warnings: []string{"lid state unavailable"},
		},
	}

	env, stdout, stderr := newTestEnv(fd)
	env.JSONOutput = true
	cmd := New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"status"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("status JSON error: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected no stderr warnings in JSON mode, got %q", stderr.String())
	}
	var got domain.DisplayStatus
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout.String(), err)
	}
	if len(got.Warnings) != 1 || got.Warnings[0] != "lid state unavailable" {
		t.Fatalf("JSON warnings = %#v, want [lid state unavailable]", got.Warnings)
	}

	envText, _, stderrText := newTestEnv(fd)
	cmdText := New(envText)
	cmdText.SilenceUsage = true
	cmdText.SilenceErrors = true
	cmdText.SetArgs([]string{"status"})
	if err := cmdText.Execute(); err != nil {
		t.Fatalf("status text error: %v", err)
	}
	if !strings.Contains(stderrText.String(), "warning: lid state unavailable") {
		t.Fatalf("expected warning on stderr in text mode, got %q", stderrText.String())
	}
}
