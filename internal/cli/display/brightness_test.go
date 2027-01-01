package display

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeBacklight struct {
	setCalled    bool
	lastSet      int
	adjustCalled bool
	lastDelta    int
	state        domain.BrightnessState
}

func (f *fakeBacklight) GetBrightness() (domain.BrightnessState, error) { return f.state, nil }
func (f *fakeBacklight) SetBrightness(percent int) (domain.BrightnessState, error) {
	f.setCalled = true
	f.lastSet = percent
	return f.state, nil
}
func (f *fakeBacklight) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	f.adjustCalled = true
	f.lastDelta = delta
	return f.state, nil
}

func TestDisplayBrightnessSetUpDown(t *testing.T) {
	t.Parallel()
	newRoot := func(fb *fakeBacklight) (*cobra.Command, *bytes.Buffer) {
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(registry.Factory[domain.Backlight]{
			Name:     "fake-backlight",
			Priority: 10,
			New:      func() (domain.Backlight, error) { return fb, nil },
		})
		var stdout, stderr bytes.Buffer
		env := &cli.Env{
			Config:    config.Default(),
			Stdout:    &stdout,
			Stderr:    &stderr,
			ColorMode: "never",
			Backlight: reg,
		}
		root := &cobra.Command{Use: "conf", SilenceUsage: true, SilenceErrors: true}
		root.PersistentFlags().BoolVar(&env.JSONOutput, "json", false, "JSON output")
		root.AddCommand(New(env))
		return root, &stdout
	}

	t.Run("set absolute values", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			args     []string
			wantPct  int
			wantJSON bool
		}{
			{name: "percent", args: []string{"display", "brightness", "set", "50%"}, wantPct: 50},
			{name: "integer", args: []string{"display", "brightness", "set", "60"}, wantPct: 60},
			{name: "ratio", args: []string{"display", "brightness", "set", "0.5"}, wantPct: 50},
			{name: "json", args: []string{"--json", "display", "brightness", "set", "50%"}, wantPct: 50, wantJSON: true},
			{name: "backend", args: []string{"display", "brightness", "set", "50%", "--backend", "fake-backlight"}, wantPct: 50},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				fb := &fakeBacklight{
					state: domain.BrightnessState{Backend: "fake", Device: "bl0", Percent: 40, Raw: 400, Max: 1000},
				}
				root, stdout := newRoot(fb)
				root.SetArgs(tc.args)
				if err := root.Execute(); err != nil {
					t.Fatalf("args %v unexpected error: %v", tc.args, err)
				}
				if !fb.setCalled || fb.lastSet != tc.wantPct {
					t.Fatalf("args %v SetBrightness called=%v pct=%d, want true/%d", tc.args, fb.setCalled, fb.lastSet, tc.wantPct)
				}
				if fb.adjustCalled {
					t.Fatalf("args %v unexpectedly called AdjustBrightness", tc.args)
				}
				if tc.wantJSON {
					var got domain.BrightnessState
					if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
						t.Fatalf("args %v invalid JSON %q: %v", tc.args, stdout.String(), err)
					}
					if got.Percent != 40 || got.Device != "bl0" {
						t.Fatalf("args %v unexpected JSON brightness state: %+v", tc.args, got)
					}
				} else if !strings.Contains(stdout.String(), "40% (400/1000 bl0)") {
					t.Fatalf("args %v stdout = %q, want %q", tc.args, stdout.String(), "40% (400/1000 bl0)")
				}
			})
		}
	})

	t.Run("up and down", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			args      []string
			wantDelta int
			wantJSON  bool
		}{
			{name: "up percent", args: []string{"display", "brightness", "up", "5%"}, wantDelta: 5},
			{name: "up integer", args: []string{"display", "brightness", "up", "10"}, wantDelta: 10},
			{name: "up json", args: []string{"--json", "display", "brightness", "up", "5%"}, wantDelta: 5, wantJSON: true},
			{name: "up backend", args: []string{"display", "brightness", "up", "5%", "--backend", "fake-backlight"}, wantDelta: 5},
			{name: "down percent", args: []string{"display", "brightness", "down", "5%"}, wantDelta: -5},
			{name: "down integer", args: []string{"display", "brightness", "down", "10"}, wantDelta: -10},
			{name: "down json", args: []string{"--json", "display", "brightness", "down", "5%"}, wantDelta: -5, wantJSON: true},
			{name: "down backend", args: []string{"display", "brightness", "down", "5%", "--backend", "fake-backlight"}, wantDelta: -5},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				fb := &fakeBacklight{
					state: domain.BrightnessState{Backend: "fake", Device: "bl0", Percent: 40, Raw: 400, Max: 1000},
				}
				root, stdout := newRoot(fb)
				root.SetArgs(tc.args)
				if err := root.Execute(); err != nil {
					t.Fatalf("args %v unexpected error: %v", tc.args, err)
				}
				if !fb.adjustCalled || fb.lastDelta != tc.wantDelta {
					t.Fatalf("args %v AdjustBrightness called=%v delta=%d, want true/%d", tc.args, fb.adjustCalled, fb.lastDelta, tc.wantDelta)
				}
				if fb.setCalled {
					t.Fatalf("args %v unexpectedly called SetBrightness", tc.args)
				}
				if tc.wantJSON {
					var got domain.BrightnessState
					if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
						t.Fatalf("args %v invalid JSON %q: %v", tc.args, stdout.String(), err)
					}
					if got.Percent != 40 || got.Device != "bl0" {
						t.Fatalf("args %v unexpected JSON brightness state: %+v", tc.args, got)
					}
				} else if !strings.Contains(stdout.String(), "40% (400/1000 bl0)") {
					t.Fatalf("args %v stdout = %q, want %q", tc.args, stdout.String(), "40% (400/1000 bl0)")
				}
			})
		}
	})

	t.Run("rejections do not invoke backend", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			args      []string
			errSubstr string
		}{
			{name: "set +5%", args: []string{"display", "brightness", "set", "+5%"}, errSubstr: "relative adjustments are not supported"},
			{name: "set -5%", args: []string{"display", "brightness", "set", "-5%"}, errSubstr: "unknown shorthand flag"},
			{name: "set -- -5%", args: []string{"display", "brightness", "set", "--", "-5%"}, errSubstr: "relative adjustments are not supported"},
			{name: "set 0%", args: []string{"display", "brightness", "set", "0%"}, errSubstr: "below min 1%"},
			{name: "set 150%", args: []string{"display", "brightness", "set", "150%"}, errSubstr: "exceeds max 100%"},
			{name: "up +5%", args: []string{"display", "brightness", "up", "+5%"}, errSubstr: "unsigned percentage"},
			{name: "down +5%", args: []string{"display", "brightness", "down", "+5%"}, errSubstr: "unsigned percentage"},
			{name: "up 0", args: []string{"display", "brightness", "up", "0"}, errSubstr: "greater than 0"},
			{name: "down 0%", args: []string{"display", "brightness", "down", "0%"}, errSubstr: "greater than 0"},
			{name: "up -5%", args: []string{"display", "brightness", "up", "-5%"}, errSubstr: "unknown shorthand flag"},
			{name: "down -5%", args: []string{"display", "brightness", "down", "-5%"}, errSubstr: "unknown shorthand flag"},
			{name: "up -- -5%", args: []string{"display", "brightness", "up", "--", "-5%"}, errSubstr: "unsigned percentage"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				fb := &fakeBacklight{
					state: domain.BrightnessState{Backend: "fake", Device: "bl0", Percent: 40, Raw: 400, Max: 1000},
				}
				root, _ := newRoot(fb)
				root.SetArgs(tc.args)
				err := root.Execute()
				if err == nil {
					t.Fatalf("args %v expected error, got nil", tc.args)
				}
				if !strings.Contains(err.Error(), tc.errSubstr) {
					t.Fatalf("args %v error = %q, want substring %q", tc.args, err.Error(), tc.errSubstr)
				}
				if fb.setCalled || fb.adjustCalled {
					t.Fatalf("args %v should not invoke backend (set=%v, adjust=%v)", tc.args, fb.setCalled, fb.adjustCalled)
				}
			})
		}
	})
}
