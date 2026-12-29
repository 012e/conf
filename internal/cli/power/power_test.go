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

type fakeBattery struct {
	status domain.BatteryStatus
	err    error
}

func (f fakeBattery) Status() (domain.BatteryStatus, error) {
	if f.err != nil {
		return domain.BatteryStatus{}, f.err
	}
	return f.status, nil
}

func intPtr(v int) *int         { return &v }
func floatPtr(v float64) *float64 { return &v }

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

func newBatteryEnv(fb fakeBattery, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Battery]("battery")
	reg.Register(registry.Factory[domain.Battery]{
		Name: "fake",
		New:  func() (domain.Battery, error) { return fb, nil },
	})
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Battery:    reg,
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

func TestPowerBatteryGetTextAndJSON(t *testing.T) {
	status := domain.BatteryStatus{
		Backend:          "fake",
		PowerSource:      domain.PowerSourceBattery,
		Percent:          82,
		State:            domain.BatteryDischarging,
		TimeRemainingSec: intPtr(3*3600 + 14*60),
		Batteries: []domain.BatteryInfo{
			{
				Name:             "BAT0",
				Percent:          82,
				State:            domain.BatteryDischarging,
				TimeRemainingSec: intPtr(3*3600 + 14*60),
				PowerWatts:       floatPtr(12.3),
				HealthPercent:    intPtr(91),
			},
			{
				Name:             "BAT1",
				Percent:          64,
				State:            domain.BatteryCharging,
				TimeRemainingSec: intPtr(42 * 60),
			},
		},
	}

	// Aggregate text
	env, stdout, _ := newBatteryEnv(fakeBattery{status: status}, false)
	cmd := power.New(env)
	cmd.SetArgs([]string{"battery", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "82% (discharging, 3h 14m remaining)" {
		t.Fatalf("got %q, want %q", got, "82% (discharging, 3h 14m remaining)")
	}

	// Aggregate JSON
	env, stdout, _ = newBatteryEnv(fakeBattery{status: status}, true)
	cmd = power.New(env)
	cmd.SetArgs([]string{"battery", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var gotStatus domain.BatteryStatus
	if err := json.Unmarshal(stdout.Bytes(), &gotStatus); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if gotStatus.Percent != 82 || len(gotStatus.Batteries) != 2 {
		t.Fatalf("unexpected json status: %+v", gotStatus)
	}

	// Named battery (case-insensitive)
	env, stdout, _ = newBatteryEnv(fakeBattery{status: status}, false)
	cmd = power.New(env)
	cmd.SetArgs([]string{"battery", "get", "bat1"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "64% (charging, 42m to full)" {
		t.Fatalf("got %q, want %q", got, "64% (charging, 42m to full)")
	}

	// Default battery via config
	env, stdout, _ = newBatteryEnv(fakeBattery{status: status}, true)
	env.Config.Defaults[config.DefaultBattery] = "BAT0"
	cmd = power.New(env)
	cmd.SetArgs([]string{"battery", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var gotBat domain.BatteryInfo
	if err := json.Unmarshal(stdout.Bytes(), &gotBat); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if gotBat.Name != "BAT0" || gotBat.Percent != 82 {
		t.Fatalf("unexpected default battery json: %+v", gotBat)
	}

	// Not charging on AC text format
	acStatus := domain.BatteryStatus{
		Backend:     "fake",
		PowerSource: domain.PowerSourceAC,
		Percent:     80,
		State:       domain.BatteryNotCharging,
	}
	env, stdout, _ = newBatteryEnv(fakeBattery{status: acStatus}, false)
	cmd = power.New(env)
	cmd.SetArgs([]string{"battery", "get"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "80% (not charging, AC)" {
		t.Fatalf("got %q, want %q", got, "80% (not charging, AC)")
	}

	// Unknown battery name & extra args
	env, _, _ = newBatteryEnv(fakeBattery{status: status}, false)
	cmd = power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"battery", "get", "BAT9"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "available: BAT0, BAT1") {
		t.Fatalf("expected available batteries error, got %v", err)
	}

	cmd = power.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"battery", "get", "BAT0", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for extra positional args")
	}
}

func TestPowerBatteryListAndBackendFlags(t *testing.T) {
	emptyEnv, stdout, _ := newBatteryEnv(fakeBattery{status: domain.BatteryStatus{Backend: "fake", Batteries: nil}}, true)
	cmd := power.New(emptyEnv)
	cmd.SetArgs([]string{"battery", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("stdout = %q, want []", got)
	}

	status := domain.BatteryStatus{
		Backend: "fake",
		Batteries: []domain.BatteryInfo{
			{
				Name:             "BAT0",
				Percent:          75,
				State:            domain.BatteryDischarging,
				PowerWatts:       floatPtr(9.5),
				TimeRemainingSec: intPtr(2 * 3600),
				HealthPercent:    intPtr(88),
			},
			{
				Name:    "BAT1",
				Percent: 80,
				State:   domain.BatteryNotCharging,
			},
		},
	}
	env, stdout, _ := newBatteryEnv(fakeBattery{status: status}, false)
	cmd = power.New(env)
	cmd.SetArgs([]string{"battery", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"NAME", "PERCENT", "STATE", "POWER", "TIME", "HEALTH", "BAT0", "75%", "9.5W", "2h", "88%", "BAT1", "not charging"} {
		if !strings.Contains(out, want) {
			t.Errorf("battery list missing %q in:\n%s", want, out)
		}
	}

	// --backend must be scoped to profile and battery, not power.
	powerEnv, _, _ := newPowerEnv(fakePower{}, false)
	root := power.New(powerEnv)
	if root.PersistentFlags().Lookup("backend") != nil || root.Flags().Lookup("backend") != nil {
		t.Fatal("expected --backend removed from power parent command")
	}
	profCmd, _, err := root.Find([]string{"profile"})
	if err != nil || profCmd.PersistentFlags().Lookup("backend") == nil {
		t.Fatalf("expected --backend on power profile (err=%v)", err)
	}
	batCmd, _, err := root.Find([]string{"battery"})
	if err != nil || batCmd.PersistentFlags().Lookup("backend") == nil {
		t.Fatalf("expected --backend on power battery (err=%v)", err)
	}
}
