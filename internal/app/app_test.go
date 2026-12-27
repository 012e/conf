package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

func TestCommandAliases(t *testing.T) {
	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	root := a.NewRootCmd()

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"audio", "output", "list"}, "list"},
		{[]string{"audio", "output", "get"}, "get"},
		{[]string{"audio", "output", "set"}, "set"},
		{[]string{"audio", "sink", "list"}, "list"},
		{[]string{"audio", "sink", "set"}, "set"},
		{[]string{"audio", "input", "list"}, "list"},
		{[]string{"audio", "input", "get"}, "get"},
		{[]string{"audio", "input", "set"}, "set"},
		{[]string{"audio", "source", "list"}, "list"},
		{[]string{"audio", "source", "set"}, "set"},
		{[]string{"audio", "outputs"}, "outputs"},
		{[]string{"audio", "sinks"}, "outputs"},
		{[]string{"audio", "inputs"}, "inputs"},
		{[]string{"audio", "sources"}, "inputs"},
		{[]string{"audio", "set-output"}, "set-output"},
		{[]string{"audio", "set-sink"}, "set-output"},
		{[]string{"audio", "set-input"}, "set-input"},
		{[]string{"audio", "set-source"}, "set-input"},
		{[]string{"audio", "volume"}, "volume"},
		{[]string{"audio", "vol"}, "volume"},
		{[]string{"audio", "volume", "get"}, "get"},
		{[]string{"audio", "volume", "set"}, "set"},
		{[]string{"audio", "mute", "status"}, "get"},
		{[]string{"sound", "output", "list"}, "list"},
		{[]string{"display", "monitor", "list"}, "list"},
		{[]string{"display", "output", "list"}, "list"},
		{[]string{"display", "monitors"}, "monitors"},
		{[]string{"display", "outputs"}, "monitors"},
		{[]string{"display", "profile", "list"}, "list"},
		{[]string{"display", "profile", "apply"}, "apply"},
		{[]string{"display", "profile", "auto"}, "auto"},
		{[]string{"display", "profile", "change"}, "auto"},
		{[]string{"display", "profile", "save"}, "save"},
		{[]string{"display", "profile", "remove"}, "remove"},
		{[]string{"display", "profiles"}, "profiles"},
		{[]string{"display", "sleep"}, "sleep"},
		{[]string{"display", "dpms"}, "sleep"},
		{[]string{"display", "screen-sleep"}, "sleep"},
		{[]string{"display", "sleep", "status"}, "get"},
		{[]string{"display", "screensaver", "status"}, "get"},
		{[]string{"display", "brightness", "get"}, "get"},
		{[]string{"display", "brightness", "set"}, "set"},
		{[]string{"input", "device", "list"}, "list"},
		{[]string{"input", "list"}, "list"},
		{[]string{"input", "touchpad", "status"}, "get"},
		{[]string{"input", "keyboard", "get"}, "status"},
		{[]string{"power", "profile", "list"}, "list"},
		{[]string{"power", "profile", "status"}, "get"},
		{[]string{"notify", "pause"}, "pause"},
		{[]string{"notify", "paused"}, "pause"},
		{[]string{"notify", "dnd"}, "pause"},
		{[]string{"notify", "pause", "status"}, "get"},
		{[]string{"notifications", "pause"}, "pause"},
		{[]string{"bluetooth"}, "bluetooth"},
		{[]string{"bt"}, "bluetooth"},
		{[]string{"bluetooth", "power"}, "power"},
		{[]string{"bt", "power", "status"}, "get"},
		{[]string{"network", "status"}, "status"},
		{[]string{"net", "active"}, "status"},
	}

	for _, tc := range cases {
		cmd, _, err := root.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v) returned error: %v", tc.args, err)
		}
		if cmd.Name() != tc.want {
			t.Errorf("Find(%v) = %q, want %q", tc.args, cmd.Name(), tc.want)
		}
	}
}

func TestHelpAvoidsJargon(t *testing.T) {
	jargon := []string{"sink", "source", "dpms", "xset", "xkb", "autorandr", "daemon"}
	cmds := [][]string{
		{"--help"},
		{"config", "--help"},
		{"audio", "--help"},
		{"audio", "volume", "--help"},
		{"audio", "mute", "--help"},
		{"audio", "output", "--help"},
		{"audio", "input", "--help"},
		{"display", "--help"},
		{"display", "monitor", "--help"},
		{"display", "profile", "--help"},
		{"display", "sleep", "--help"},
		{"display", "screensaver", "--help"},
		{"display", "brightness", "--help"},
		{"input", "--help"},
		{"input", "touchpad", "--help"},
		{"input", "device", "--help"},
		{"input", "keyboard", "--help"},
		{"input", "keyboard", "layout", "--help"},
		{"input", "keyboard", "options", "--help"},
		{"power", "--help"},
		{"power", "profile", "--help"},
		{"net", "--help"},
		{"notify", "--help"},
		{"notify", "pause", "--help"},
		{"bluetooth", "--help"},
		{"bluetooth", "power", "--help"},
	}

	for _, args := range cmds {
		var out bytes.Buffer
		a := New(config.Default(), "", nil, &out, &out)
		root := a.NewRootCmd()
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		// Ignore the Aliases: section on a command's own help page since
		// compatibility aliases (sink, source, dpms) intentionally remain usable.
		var filtered []string
		skipAliases := false
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.TrimSpace(line) == "Aliases:" {
				skipAliases = true
				continue
			}
			if skipAliases {
				if strings.TrimSpace(line) == "" {
					skipAliases = false
				}
				continue
			}
			filtered = append(filtered, line)
		}
		lower := strings.ToLower(strings.Join(filtered, "\n"))
		for _, term := range jargon {
			if strings.Contains(lower, term) {
				t.Errorf("help for %v still contains jargon %q:\n%s", args, term, out.String())
			}
		}
	}
}

func TestResolveAliasFallback(t *testing.T) {
	cfg, err := config.ParseString(`
[aliases.audio_outputs]
speakers = "out-new"

[aliases.audio_sinks]
speakers = "out-old"
headset = "out-legacy"

[aliases.audio_inputs]
mic = "in-new"

[aliases.audio_sources]
boom = "in-legacy"
`)
	if err != nil {
		t.Fatalf("ParseString failed: %v", err)
	}
	a := New(cfg, "", nil, &bytes.Buffer{}, &bytes.Buffer{})

	if got := a.resolveAlias("speakers", "audio_outputs", "audio_sinks"); got != "out-new" {
		t.Errorf("new alias should win: got %q, want out-new", got)
	}
	if got := a.resolveAlias("headset", "audio_outputs", "audio_sinks"); got != "out-legacy" {
		t.Errorf("legacy sink alias should still resolve: got %q, want out-legacy", got)
	}
	if got := a.resolveAlias("mic", "audio_inputs", "audio_sources"); got != "in-new" {
		t.Errorf("new input alias failed: got %q, want in-new", got)
	}
	if got := a.resolveAlias("boom", "audio_inputs", "audio_sources"); got != "in-legacy" {
		t.Errorf("legacy source alias failed: got %q, want in-legacy", got)
	}
	if got := a.resolveAlias("unknown", "audio_outputs", "audio_sinks"); got != "unknown" {
		t.Errorf("unmatched alias should pass through: got %q, want unknown", got)
	}
}

type stubAudioNoSwitch struct {
	status domain.AudioStatus
}

func (s stubAudioNoSwitch) Status() (domain.AudioStatus, error) { return s.status, nil }
func (s stubAudioNoSwitch) SetVolume(string) (int, error)       { return s.status.Volume, nil }
func (s stubAudioNoSwitch) SetMute(string) (bool, error)        { return s.status.Muted, nil }
func (s stubAudioNoSwitch) ListSinks() ([]domain.AudioDevice, error) {
	if s.status.Sink == nil {
		return nil, nil
	}
	return []domain.AudioDevice{*s.status.Sink}, nil
}

type stubBacklight struct {
	state domain.BrightnessState
}

func (s stubBacklight) GetBrightness() (domain.BrightnessState, error)       { return s.state, nil }
func (s stubBacklight) SetBrightness(string) (domain.BrightnessState, error) { return s.state, nil }

type stubKeyboard struct {
	state domain.KeyboardState
}

func (s stubKeyboard) GetKeyboard() (domain.KeyboardState, error) { return s.state, nil }
func (s stubKeyboard) SetKeyboardLayout(string, string) (domain.KeyboardState, error) {
	return s.state, nil
}
func (s stubKeyboard) SetKeyboardOptions(string) (domain.KeyboardState, error) { return s.state, nil }

func TestNewPreservesInjectedConfigAndRegistries(t *testing.T) {
	badCfg := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(badCfg, []byte("this is = [not valid toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.ParseString(`
[backends]
audio = "custom"
`)
	if err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	a := New(cfg, badCfg, nil, &out, &errBuf)
	customAudio := registry.New[domain.Audio]("audio")
	customAudio.Register(registry.Factory[domain.Audio]{
		Name:     "custom",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Audio, error) {
			return stubAudioNoSwitch{
				status: domain.AudioStatus{
					Backend:  "custom",
					Volume:   42,
					Sink:     &domain.AudioDevice{Description: "Stub Speakers"},
					Warnings: []string{"test warning"},
				},
			}, nil
		},
	})
	a.Audio = customAudio

	root := a.NewRootCmd()
	root.SetArgs([]string{"audio", "status"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(audio status) failed: %v", err)
	}
	if !strings.Contains(out.String(), "42%") || !strings.Contains(out.String(), "Stub Speakers") {
		t.Errorf("unexpected stdout: %q", out.String())
	}
	if !strings.Contains(errBuf.String(), "test warning") {
		t.Errorf("expected warning on stderr, got: %q", errBuf.String())
	}
	if a.Config.BackendOverride("audio") != "custom" {
		t.Errorf("injected config was overwritten: got %q", a.Config.BackendOverride("audio"))
	}
}

func TestVersionAndConfigPathSkipBrokenConfig(t *testing.T) {
	badCfg := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(badCfg, []byte("[invalid toml"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--config", badCfg, "version"}, "conf " + Version},
		{[]string{"--config", badCfg, "config", "path"}, badCfg},
		{[]string{"--config", badCfg, "config"}, "Available Commands:"},
	} {
		var out, errBuf bytes.Buffer
		code := Run(tc.args, &out, &errBuf)
		if code != 0 {
			t.Fatalf("Run(%v) exited %d, stderr: %s", tc.args, code, errBuf.String())
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("Run(%v) stdout = %q, want substring %q", tc.args, out.String(), tc.want)
		}
	}
}

func TestDoctorGlobalBackendOverride(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)

	audioReg := registry.New[domain.Audio]("audio")
	audioReg.Register(registry.Factory[domain.Audio]{
		Name:     "wpctl",
		Priority: 90,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (domain.Audio, error) { return stubAudioNoSwitch{}, nil },
	})
	a.Audio = audioReg

	root := a.NewRootCmd()
	root.SetArgs([]string{"--json", "--backend", "wpctl", "doctor"})
	if err := root.Execute(); err != nil {
		t.Fatalf("doctor --backend wpctl failed: %v", err)
	}

	var payload struct {
		Domains []registry.DomainReport `json:"domains"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode doctor json: %v\n%s", err, out.String())
	}
	if len(payload.Domains) != 10 {
		t.Fatalf("expected 10 domains in doctor report, got %d", len(payload.Domains))
	}

	sawAudio := false
	for _, dr := range payload.Domains {
		if strings.Contains(dr.Error, "unknown override backend") {
			t.Errorf("domain %q unexpectedly reported unknown override backend: %s", dr.Domain, dr.Error)
		}
		if dr.Domain == "audio" {
			sawAudio = true
			if dr.Selected != "wpctl" {
				t.Errorf("audio selected = %q, want wpctl", dr.Selected)
			}
			if len(dr.Backends) == 0 || !dr.Backends[0].Override {
				t.Errorf("expected wpctl to be marked override: %+v", dr.Backends)
			}
		}
	}
	if !sawAudio {
		t.Fatal("missing audio domain in doctor report")
	}

	out.Reset()
	errBuf.Reset()
	root = a.NewRootCmd()
	root.SetArgs([]string{"--backend", "nope", "doctor"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for unknown --backend nope")
	}
	if !strings.Contains(err.Error(), `unknown backend "nope"`) {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestDisplayBrightnessDecoupledFromDisplay(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Display = registry.New[domain.Display]("display")
	a.Backlight = registry.New[domain.Backlight]("backlight")
	a.Backlight.Register(registry.Factory[domain.Backlight]{
		Name:     "sysfs",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Backlight, error) {
			return stubBacklight{
				state: domain.BrightnessState{Device: "intel_backlight", Percent: 65, Raw: 650, Max: 1000},
			}, nil
		},
	})

	root := a.NewRootCmd()
	root.SetArgs([]string{"display", "brightness", "get"})
	if err := root.Execute(); err != nil {
		t.Fatalf("display brightness get failed without Display backend: %v", err)
	}
	if !strings.Contains(out.String(), "65% (650/1000 intel_backlight)") {
		t.Errorf("unexpected output: %q", out.String())
	}
}

func TestInputKeyboardDecoupledFromInput(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Input = registry.New[domain.Input]("input")
	a.Keyboard = registry.New[domain.Keyboard]("keyboard")
	a.Keyboard.Register(registry.Factory[domain.Keyboard]{
		Name:     "setxkbmap",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Keyboard, error) {
			return stubKeyboard{
				state: domain.KeyboardState{Layout: "us", Variant: "intl", Options: "ctrl:nocaps"},
			}, nil
		},
	})

	root := a.NewRootCmd()
	root.SetArgs([]string{"input", "keyboard", "status"})
	if err := root.Execute(); err != nil {
		t.Fatalf("input keyboard status failed without Input backend: %v", err)
	}
	want := "layout=us variant=intl options=ctrl:nocaps"
	if !strings.Contains(out.String(), want) {
		t.Errorf("stdout = %q, want substring %q", out.String(), want)
	}
}

func TestParentCommandsShowHelpWithoutSubcommand(t *testing.T) {
	cmds := [][]string{
		{"config"},
		{"audio"},
		{"audio", "volume"},
		{"audio", "mute"},
		{"audio", "output"},
		{"audio", "input"},
		{"display"},
		{"display", "monitor"},
		{"display", "profile"},
		{"display", "sleep"},
		{"display", "screensaver"},
		{"display", "brightness"},
		{"input"},
		{"input", "touchpad"},
		{"input", "device"},
		{"input", "keyboard"},
		{"input", "keyboard", "layout"},
		{"input", "keyboard", "options"},
		{"power"},
		{"power", "profile"},
		{"net"},
		{"bluetooth"},
		{"bluetooth", "power"},
		{"bt"},
		{"bt", "power"},
		{"notify"},
		{"notify", "pause"},
	}

	for _, args := range cmds {
		var out, errBuf bytes.Buffer
		a := New(config.Default(), "", nil, &out, &errBuf)
		// Leave all registries empty so any accidental backend invocation fails.
		a.Audio = registry.New[domain.Audio]("audio")
		a.Display = registry.New[domain.Display]("display")
		a.DPMS = registry.New[domain.DPMS]("dpms")
		a.Backlight = registry.New[domain.Backlight]("backlight")
		a.Input = registry.New[domain.Input]("input")
		a.Keyboard = registry.New[domain.Keyboard]("keyboard")
		a.Power = registry.New[domain.Power]("power")
		a.Net = registry.New[domain.Net]("net")
		a.BT = registry.New[domain.Bluetooth]("bt")
		a.Notify = registry.New[domain.Notify]("notify")

		root := a.NewRootCmd()
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed (expected help, not action): %v", args, err)
		}
		if !strings.Contains(out.String(), "Available Commands:") {
			t.Errorf("Execute(%v) did not display help:\n%s", args, out.String())
		}
	}
}

func TestDisplayBrightnessRejectsInvalidArgs(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Backlight = registry.New[domain.Backlight]("backlight")
	a.Backlight.Register(registry.Factory[domain.Backlight]{
		Name:     "sysfs",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Backlight, error) {
			return stubBacklight{
				state: domain.BrightnessState{Device: "intel_backlight", Percent: 50, Raw: 500, Max: 1000},
			}, nil
		},
	})

	for _, args := range [][]string{
		{"display", "brightness", "set"},
		{"display", "brightness", "50%", "extra"},
		{"display", "brightness", "50%"},
	} {
		root := a.NewRootCmd()
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Errorf("expected error for %v, got nil", args)
		}
	}
}

func TestAudioSwitcherRequiredErrors(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Audio = registry.New[domain.Audio]("audio")
	a.Audio.Register(registry.Factory[domain.Audio]{
		Name:     "amixer",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New:      func() (domain.Audio, error) { return stubAudioNoSwitch{}, nil },
	})

	for _, args := range [][]string{
		{"audio", "input", "list"},
		{"audio", "input", "get"},
		{"audio", "input", "set", "mic"},
		{"audio", "output", "set", "speakers"},
		{"audio", "inputs"},
		{"audio", "set-output", "speakers"},
		{"audio", "set-input", "mic"},
	} {
		root := a.NewRootCmd()
		root.SetArgs(args)
		err := root.Execute()
		if err == nil {
			t.Fatalf("expected error for %v with non-switching audio backend", args)
		}
		if !strings.Contains(err.Error(), `does not support switching devices or listing inputs`) {
			t.Errorf("unexpected error for %v: %v", args, err)
		}
	}
}
