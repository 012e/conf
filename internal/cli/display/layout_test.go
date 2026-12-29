package display

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
)

type fakeArranger struct {
	fakeDisplay
	screens []domain.DisplayScreen
	applied [][]domain.DisplayScreen
}

func (f *fakeArranger) GetLayout(bool) ([]domain.DisplayScreen, error) {
	return cloneScreens(f.screens), nil
}

func (f *fakeArranger) ApplyLayout(screens []domain.DisplayScreen, _ bool) error {
	f.applied = append(f.applied, cloneScreens(screens))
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
	screens := sampleScreens()
	out := renderStaticLayout(screens, 76, term.Plain())
	for _, want := range []string{"eDP-1 *", "DP-1", "1920x1080", "2560x1440", "off: HDMI-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("static layout missing %q:\n%s", want, out)
		}
	}

	// Snap near sibling edge.
	screens[1].X = 1950
	screens[1].Y = 390
	snapScreen(screens, 1, defaultSnap)
	if screens[1].X != 1920 || screens[1].Y != 360 {
		t.Fatalf("expected DP-1 to snap to (1920, 360), got (%d, %d)", screens[1].X, screens[1].Y)
	}
}

func TestLayoutTUIConfirmAndRevert(t *testing.T) {
	arr := &fakeArranger{screens: sampleScreens()}
	m := newLayoutModel(arr, arr.screens, false, term.Plain())

	// Rotate eDP-1, mark DP-1 primary, apply, then revert via 'n'.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(layoutModel)
	if m.screens[0].Rotate != "right" {
		t.Fatalf("expected eDP-1 rotate right, got %q", m.screens[0].Rotate)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(layoutModel)
	if m.mode != modeConfirm {
		t.Fatalf("expected modeConfirm after enter")
	}
	if len(arr.applied) != 1 {
		t.Fatalf("expected 1 apply call, got %d", len(arr.applied))
	}

	// Revert on timeout.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(layoutModel)
	if m.mode != modeEdit {
		t.Fatalf("expected modeEdit after revert")
	}
	if len(arr.applied) != 2 {
		t.Fatalf("expected revert apply call, got %d total", len(arr.applied))
	}
	if arr.applied[1][0].Rotate != "normal" {
		t.Fatalf("expected original layout reverted, got %+v", arr.applied[1][0])
	}

	// Apply again and confirm with 'y'.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(layoutModel)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(layoutModel)
	if !m.applied || cmd == nil {
		t.Fatalf("expected applied=true and quit cmd on 'y'")
	}
}

func TestLayoutTUIMouseSelectDragAndOffTray(t *testing.T) {
	arr := &fakeArranger{screens: sampleScreens()}
	m := newLayoutModel(arr, arr.screens, false, term.Plain())

	// Render once to ensure layout stays consistent with hit zones.
	_ = m.View()

	// Click center of DP-1 box.
	var dpBox boxRect
	for _, b := range m.proj.boxes {
		if b.idx == 1 {
			dpBox = b
		}
	}
	startX := dpBox.x + dpBox.w/2 + 1
	startY := dpBox.y + dpBox.h/2 + 2

	updated, _ := m.Update(tea.MouseMsg{X: startX, Y: startY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(layoutModel)
	if m.selected != 1 || !m.dragging {
		t.Fatalf("expected DP-1 selected and dragging, got sel=%d dragging=%v", m.selected, m.dragging)
	}

	// Drag down a few rows.
	updated, _ = m.Update(tea.MouseMsg{X: startX, Y: startY + 2, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	m = updated.(layoutModel)
	if m.screens[1].Y == 0 {
		t.Fatalf("expected DP-1 Y to change on drag, still 0")
	}

	updated, _ = m.Update(tea.MouseMsg{X: startX, Y: startY + 2, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	m = updated.(layoutModel)
	if m.dragging {
		t.Fatalf("expected dragging=false after release")
	}

	// Click disabled HDMI-1 in the off tray.
	if len(m.offTrayHits) != 1 {
		t.Fatalf("expected 1 off tray hit, got %+v", m.offTrayHits)
	}
	hit := m.offTrayHits[0]
	updated, _ = m.Update(tea.MouseMsg{X: hit.start, Y: m.offTrayRow, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(layoutModel)
	if m.selected != 2 {
		t.Fatalf("expected HDMI-1 (idx 2) selected from off tray, got %d", m.selected)
	}
}

func TestLayoutTUIConfirmTimeoutReverts(t *testing.T) {
	arr := &fakeArranger{screens: sampleScreens()}
	m := newLayoutModel(arr, arr.screens, false, term.Plain())

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(layoutModel)
	for i := 0; i < confirmSeconds; i++ {
		updated, _ = m.Update(tickMsg{})
		m = updated.(layoutModel)
	}
	if m.mode != modeEdit || len(arr.applied) != 2 || !strings.Contains(m.status, "reverted") {
		t.Fatalf("expected timeout revert: mode=%v applied=%d status=%q", m.mode, len(arr.applied), m.status)
	}
}

func TestLayoutSubcommandNonTTYAndJSON(t *testing.T) {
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
