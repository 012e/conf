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
	"conf/internal/term"
	"conf/internal/tui/layoutcanvas"
)

type fakeArranger struct {
	fakeDisplay
	screens []domain.DisplayScreen
	applied [][]domain.DisplayScreen
}

func (f *fakeArranger) GetLayout(bool) ([]domain.DisplayScreen, error) {
	return layoutcanvas.CloneScreens(f.screens), nil
}

func (f *fakeArranger) ApplyLayout(screens []domain.DisplayScreen, _ bool) error {
	f.applied = append(f.applied, layoutcanvas.CloneScreens(screens))
	return nil
}

func sampleScreens() []domain.DisplayScreen {
	return []domain.DisplayScreen{
		{Name: "eDP-1", Enabled: true, Primary: true, X: 0, Y: 360, Width: 1920, Height: 1080, Rotate: "normal"},
		{Name: "DP-1", Enabled: true, Primary: false, X: 1920, Y: 0, Width: 2560, Height: 1440, Rotate: "normal"},
		{Name: "HDMI-1", Enabled: false, Primary: false, X: 0, Y: 0, Width: 1920, Height: 1080, Rotate: "normal"},
	}
}

func TestRenderStaticLayoutAndSnap(t *testing.T) {
	t.Parallel()
	screens := sampleScreens()
	out := layoutcanvas.RenderStatic(screens, 76, term.Plain())
	for _, want := range []string{"eDP-1 *", "DP-1", "1920x1080", "2560x1440", "off: HDMI-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("static layout missing %q:\n%s", want, out)
		}
	}

	// Snap near sibling edge.
	screens[1].X = 1950
	screens[1].Y = 390
	layoutcanvas.SnapScreen(screens, 1, layoutcanvas.DefaultSnap)
	if screens[1].X != 1920 || screens[1].Y != 360 {
		t.Fatalf("expected DP-1 to snap to (1920, 360), got (%d, %d)", screens[1].X, screens[1].Y)
	}
}

func TestLayoutSubcommandNonTTYAndJSON(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Display]("display")
	reg.Register(registry.Factory[domain.Display]{
		Name:     "fake-arranger",
		Priority: 10,
		New:      func() (domain.Display, error) { return arr, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Display:   reg,
	}

	cmd := New(env)
	cmd.SetArgs([]string{"arrange"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("arrange non-tty error: %v", err)
	}
	if !strings.Contains(stdout.String(), "eDP-1 *") {
		t.Fatalf("expected static layout output, got %q", stdout.String())
	}

	stdout.Reset()
	env.JSONOutput = true
	cmd = New(env)
	cmd.SetArgs([]string{"arrange"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("arrange json error: %v", err)
	}
	if !strings.Contains(stdout.String(), `"name": "DP-1"`) {
		t.Fatalf("expected JSON screens, got %q", stdout.String())
	}

	// --no-tui prints static layout explicitly.
	stdout.Reset()
	env.JSONOutput = false
	cmd = New(env)
	cmd.SetArgs([]string{"arrange", "--no-tui"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("arrange --no-tui error: %v", err)
	}
	if !strings.Contains(stdout.String(), "eDP-1 *") {
		t.Fatalf("expected static layout with --no-tui, got %q", stdout.String())
	}

	// Nil screens slice emits JSON [] instead of null.
	arr.screens = nil
	stdout.Reset()
	env.JSONOutput = true
	cmd = New(env)
	cmd.SetArgs([]string{"arrange"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("arrange empty json error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("expected empty JSON array [], got %q", got)
	}
}

func TestMonitorListNilSliceJSON(t *testing.T) {
	t.Parallel()
	fd := &fakeDisplay{}
	env, stdout, _ := newTestEnv(fd)
	env.JSONOutput = true
	cmd := New(env)
	cmd.SetArgs([]string{"monitor", "list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("monitor list json error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("expected empty JSON array [], got %q", got)
	}
}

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
