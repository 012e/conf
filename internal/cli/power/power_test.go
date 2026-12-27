package power_test

import (
	"bytes"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/power"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakePower struct{}

func (fakePower) Status() (domain.PowerStatus, error) {
	return domain.PowerStatus{Backend: "fake", Profile: "balanced", Profiles: []string{"balanced"}}, nil
}
func (fakePower) SetProfile(string) (string, error) { return "balanced", nil }

func TestPowerStatusRejectsArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Power]("power")
	reg.Register(registry.Factory[domain.Power]{
		Name: "fake",
		New:  func() (domain.Power, error) { return fakePower{}, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Power:     reg,
	}

	cmd := power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"status", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected power status to reject positional args")
	}
}
