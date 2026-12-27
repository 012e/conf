package power_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/power"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakePower struct {
	status domain.PowerStatus
	err    error
}

func (f fakePower) Status() (domain.PowerStatus, error) {
	if f.err != nil {
		return domain.PowerStatus{}, f.err
	}
	if f.status.Backend == "" && f.status.Profile == "" && f.status.Profiles == nil && len(f.status.Warnings) == 0 {
		return domain.PowerStatus{Backend: "fake", Profile: "balanced", Profiles: []string{"balanced"}}, nil
	}
	return f.status, nil
}
func (fakePower) SetProfile(string) (string, error) { return "balanced", nil }

func newPowerEnv(fp fakePower, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Power]("power")
	reg.Register(registry.Factory[domain.Power]{
		Name: "fake",
		New:  func() (domain.Power, error) { return fp, nil },
	})
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Power:      reg,
	}, &stdout, &stderr
}

func TestPowerProfileGetRejectsArgs(t *testing.T) {
	env, _, _ := newPowerEnv(fakePower{}, false)

	cmd := power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"profile", "get", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected power profile get to reject positional args")
	}
}

func TestPowerProfileListJSONEmptyIsArray(t *testing.T) {
	env, stdout, _ := newPowerEnv(fakePower{
		status: domain.PowerStatus{Backend: "fake", Profiles: nil},
	}, true)

	cmd := power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"profile", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := strings.TrimSpace(stdout.String())
	if got != "[]" {
		t.Fatalf("stdout = %q, want %q", got, "[]")
	}
}

func TestPowerProfileListJSONProfiles(t *testing.T) {
	env, stdout, _ := newPowerEnv(fakePower{
		status: domain.PowerStatus{Backend: "fake", Profile: "balanced", Profiles: []string{"power-saver", "balanced", "performance"}},
	}, true)

	cmd := power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"profile", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid json %q: %v", stdout.String(), err)
	}
	if len(got) != 3 || got[0] != "power-saver" || got[1] != "balanced" || got[2] != "performance" {
		t.Fatalf("got = %v, want [power-saver balanced performance]", got)
	}
}

func TestPowerProfileListReturnsErrorOnEmptyWithWarnings(t *testing.T) {
	for _, jsonOut := range []bool{false, true} {
		name := "text"
		if jsonOut {
			name = "json"
		}
		t.Run(name, func(t *testing.T) {
			env, stdout, _ := newPowerEnv(fakePower{
				status: domain.PowerStatus{
					Backend:  "fake",
					Profiles: nil,
					Warnings: []string{"powerprofilesctl list failed", "service unavailable"},
				},
			}, jsonOut)

			cmd := power.New(env)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs([]string{"profile", "list"})
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error when profiles empty and warnings present (stdout=%q)", stdout.String())
			}
			if !strings.Contains(err.Error(), "powerprofilesctl list failed") || !strings.Contains(err.Error(), "service unavailable") {
				t.Fatalf("error = %q, expected joined warnings", err.Error())
			}
		})
	}
}
