package app

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

var updateGolden = flag.Bool("update", false, "update golden files")

func assertGolden(t *testing.T, relPath, got string) {
	t.Helper()
	path := filepath.Join("testdata", relPath)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	wantBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update to create)", path, err)
	}
	want := string(wantBytes)
	if got != want {
		t.Errorf("golden mismatch for %s (run with -update if intentional)\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestLegacyAliasesRemoved(t *testing.T) {
	t.Parallel()
	// High-risk legacy/jargon aliases; testdata/command_tree.golden guards the full command surface.
	removed := [][]string{
		{"sound"},
		{"audio", "sink"},
		{"audio", "source"},
		{"display", "dpms"},
		{"network"},
		{"bt"},
		{"input"},
		{"pointer"},
		{"keyboard"},
		{"default-apps", "list"},
		{"notify", "dnd"},
	}

	for _, args := range removed {
		var out, errBuf bytes.Buffer
		a := New(config.Default(), "", nil, &out, &errBuf)
		root := a.NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Errorf("expected legacy command %v to be rejected, but it succeeded", args)
		}
	}
}

func TestHelpAvoidsJargon(t *testing.T) {
	t.Parallel()
	jargon := []string{"sink", "source", "dpms", "xset", "xkb", "xinput", "autorandr", "daemon"}

	runHelp := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		a := New(config.Default(), "", nil, &out, &out)
		root := a.NewRootCmd()
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append(args, "--help"))
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		return out.String()
	}

	var walk func(cmd *cobra.Command, path []string)
	walk = func(cmd *cobra.Command, path []string) {
		helpOut := runHelp(path...)
		lower := strings.ToLower(helpOut)
		for _, term := range jargon {
			if strings.Contains(lower, term) {
				t.Errorf("help for %v contains jargon %q:\n%s", append([]string(nil), path...), term, helpOut)
			}
		}
		for _, sub := range cmd.Commands() {
			if sub.Hidden {
				continue
			}
			// Skip Cobra auto-generated built-in commands whose boilerplate text is outside conf's control.
			if len(path) == 0 && (sub.Name() == "help" || sub.Name() == "completion") {
				continue
			}
			walk(sub, append(append([]string(nil), path...), sub.Name()))
		}
	}

	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	walk(a.NewRootCmd(), nil)
}

type stubAudioNoSwitch struct {
	status domain.AudioStatus
}

func (s stubAudioNoSwitch) Status() (domain.AudioStatus, error) { return s.status, nil }
func (s stubAudioNoSwitch) SetVolume(int) (int, error)         { return s.status.Volume, nil }
func (s stubAudioNoSwitch) AdjustVolume(int) (int, error)      { return s.status.Volume, nil }
func (s stubAudioNoSwitch) SetMute(string) (bool, error)       { return s.status.Muted, nil }
func (s stubAudioNoSwitch) ListSinks() ([]domain.AudioDevice, error) {
	if s.status.Sink == nil {
		return nil, nil
	}
	return []domain.AudioDevice{*s.status.Sink}, nil
}

type stubBacklight struct {
	state domain.BrightnessState
}

func (s stubBacklight) GetBrightness() (domain.BrightnessState, error)  { return s.state, nil }
func (s stubBacklight) SetBrightness(int) (domain.BrightnessState, error) { return s.state, nil }
func (s stubBacklight) AdjustBrightness(int) (domain.BrightnessState, error) {
	return s.state, nil
}

type stubSession struct {
	state domain.SessionState
}

func (s stubSession) Status() (domain.SessionState, error) { return s.state, nil }
func (s stubSession) SetSleep(string) (domain.SessionState, error) {
	return s.state, nil
}
func (s stubSession) SetSleepTimeouts(t domain.SleepTimeouts) (domain.SessionState, error) {
	standby, suspend, off := s.state.StandbySec, s.state.SuspendSec, s.state.OffSec
	if t.StandbySec != nil {
		standby = *t.StandbySec
	}
	if t.SuspendSec != nil {
		suspend = *t.SuspendSec
	}
	if t.OffSec != nil {
		off = *t.OffSec
	}
	if err := domain.ValidateSleepTimeouts(standby, suspend, off); err != nil {
		return s.state, err
	}
	return s.state, nil
}
func (s stubSession) SetScreenSaver(string) (domain.SessionState, error) {
	return s.state, nil
}
func (s stubSession) SetScreenSaverTimeout(int) (domain.SessionState, error) {
	return s.state, nil
}

func TestNewPreservesInjectedConfigAndRegistries(t *testing.T) {
	t.Parallel()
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
	root.SetArgs([]string{"audio", "volume", "get"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(audio volume get) failed: %v", err)
	}
	if !strings.Contains(out.String(), "42%") {
		t.Errorf("unexpected volume stdout: %q", out.String())
	}
	out.Reset()
	root = a.NewRootCmd()
	root.SetArgs([]string{"audio", "speaker", "get"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(audio speaker get) failed: %v", err)
	}
	if !strings.Contains(out.String(), "Stub Speakers") {
		t.Errorf("unexpected speaker stdout: %q", out.String())
	}
	if a.Config.BackendOverride("audio") != "custom" {
		t.Errorf("injected config was overwritten: got %q", a.Config.BackendOverride("audio"))
	}
}

func TestVersionAndConfigPathSkipBrokenConfig(t *testing.T) {
	t.Parallel()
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

func TestDoctorBackendOverride(t *testing.T) {
	t.Parallel()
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

	for _, args := range [][]string{
		{"--json", "doctor", "--backend", "wpctl"},
		{"--json", "doctor", "--backend", "audio=wpctl"},
	} {
		out.Reset()
		root := a.NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}

		var payload struct {
			Domains []registry.DomainReport `json:"domains"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode doctor json: %v\n%s", err, out.String())
		}
		if len(payload.Domains) != 13 {
			t.Fatalf("expected 13 domains in doctor report, got %d", len(payload.Domains))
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
	}

	out.Reset()
	errBuf.Reset()
	root := a.NewRootCmd()
	root.SetArgs([]string{"doctor", "--backend", "nope"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), `unknown backend "nope"`) {
		t.Fatalf("expected unknown backend error, got: %v", err)
	}

	root = a.NewRootCmd()
	root.SetArgs([]string{"doctor", "--backend", "bad=wpctl"})
	err = root.Execute()
	if err == nil || !strings.Contains(err.Error(), `unknown domain "bad"`) {
		t.Fatalf("expected unknown domain error, got: %v", err)
	}

	// Repeatable --backend overrides work across domains and reject malformed/conflicting entries.
	displayReg := registry.New[domain.Display]("display")
	displayReg.Register(registry.Factory[domain.Display]{
		Name:     "xrandr",
		Priority: 90,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (domain.Display, error) { return nil, nil },
	})
	a.Display = displayReg
	audioReg.Register(registry.Factory[domain.Audio]{
		Name:     "pactl",
		Priority: 80,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (domain.Audio, error) { return stubAudioNoSwitch{}, nil },
	})

	out.Reset()
	root = a.NewRootCmd()
	root.SetArgs([]string{"--json", "doctor", "--backend", "audio=pactl", "--backend", "display=xrandr"})
	if err := root.Execute(); err != nil {
		t.Fatalf("repeatable doctor --backend failed: %v", err)
	}
	var payload struct {
		Domains []registry.DomainReport `json:"domains"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode doctor json: %v\n%s", err, out.String())
	}
	for _, dr := range payload.Domains {
		if dr.Domain == "audio" && dr.Selected != "pactl" {
			t.Errorf("audio selected = %q, want pactl", dr.Selected)
		}
		if dr.Domain == "display" && dr.Selected != "xrandr" {
			t.Errorf("display selected = %q, want xrandr", dr.Selected)
		}
	}

	for _, badArgs := range [][]string{
		{"doctor", "--backend", ""},
		{"doctor", "--backend", "   "},
		{"doctor", "--backend", "=wpctl"},
		{"doctor", "--backend", "audio="},
		{"doctor", "--backend", "audio=wpctl", "--backend", "audio=pactl"},
		{"doctor", "--backend", "wpctl", "--backend", "pactl"},
	} {
		root = a.NewRootCmd()
		root.SetArgs(badArgs)
		if err := root.Execute(); err == nil {
			t.Errorf("expected error for %v, got nil", badArgs)
		}
	}
}

func TestDoctorSharedBackendNameAcrossDomains(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)

	displayReg := registry.New[domain.Display]("display")
	displayReg.Register(registry.Factory[domain.Display]{
		Name:     "xrandr",
		Priority: 80,
		Probe:    func() registry.ProbeResult { return registry.OK("display xrandr") },
		New:      func() (domain.Display, error) { return nil, nil },
	})
	a.Display = displayReg

	backlightReg := registry.New[domain.Backlight]("backlight")
	backlightReg.Register(registry.Factory[domain.Backlight]{
		Name:     "logind",
		Priority: 90,
		Probe:    func() registry.ProbeResult { return registry.OK("logind ready") },
		New:      func() (domain.Backlight, error) { return stubBacklight{}, nil },
	})
	backlightReg.Register(registry.Factory[domain.Backlight]{
		Name:     "xrandr",
		Priority: 60,
		Probe:    func() registry.ProbeResult { return registry.OK("backlight xrandr") },
		New:      func() (domain.Backlight, error) { return stubBacklight{}, nil },
	})
	a.Backlight = backlightReg

	// Scoped backlight=xrandr overrides only backlight.
	root := a.NewRootCmd()
	root.SetArgs([]string{"--json", "doctor", "--backend", "backlight=xrandr"})
	if err := root.Execute(); err != nil {
		t.Fatalf("doctor --backend backlight=xrandr failed: %v", err)
	}
	var scoped struct {
		Domains []registry.DomainReport `json:"domains"`
	}
	if err := json.Unmarshal(out.Bytes(), &scoped); err != nil {
		t.Fatalf("decode doctor json: %v\n%s", err, out.String())
	}
	for _, dr := range scoped.Domains {
		if dr.Domain == "backlight" {
			if dr.Selected != "xrandr" {
				t.Errorf("backlight selected = %q, want xrandr", dr.Selected)
			}
			for _, br := range dr.Backends {
				if br.Name == "xrandr" && !br.Override {
					t.Errorf("expected backlight xrandr marked override: %+v", br)
				}
			}
		}
		if dr.Domain == "display" {
			for _, br := range dr.Backends {
				if br.Override {
					t.Errorf("display backend should not be marked override for backlight=xrandr: %+v", br)
				}
			}
		}
	}

	// Bare --backend xrandr overrides both display and backlight without conflict.
	out.Reset()
	root = a.NewRootCmd()
	root.SetArgs([]string{"--json", "doctor", "--backend", "xrandr"})
	if err := root.Execute(); err != nil {
		t.Fatalf("doctor --backend xrandr failed: %v", err)
	}
	var bare struct {
		Domains []registry.DomainReport `json:"domains"`
	}
	if err := json.Unmarshal(out.Bytes(), &bare); err != nil {
		t.Fatalf("decode doctor json: %v\n%s", err, out.String())
	}
	for _, dr := range bare.Domains {
		if dr.Domain == "display" || dr.Domain == "backlight" {
			if dr.Selected != "xrandr" {
				t.Errorf("%s selected = %q, want xrandr", dr.Domain, dr.Selected)
			}
			foundOverride := false
			for _, br := range dr.Backends {
				if br.Name == "xrandr" && br.Override {
					foundOverride = true
				}
			}
			if !foundOverride {
				t.Errorf("expected %s xrandr marked override: %+v", dr.Domain, dr.Backends)
			}
		}
	}
}

func TestDisplayBrightnessAndSessionDecoupledFromDisplay(t *testing.T) {
	t.Parallel()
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
	a.Session = registry.New[domain.Session]("session")
	a.Session.Register(registry.Factory[domain.Session]{
		Name:     "xset",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Session, error) {
			return stubSession{
				state: domain.SessionState{Enabled: true, OffSec: 600, ScreenSaver: false},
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

	out.Reset()
	root = a.NewRootCmd()
	root.SetArgs([]string{"session", "idle", "get", "--backend", "xset"})
	if err := root.Execute(); err != nil {
		t.Fatalf("session idle get failed without Display backend: %v", err)
	}
	if !strings.Contains(out.String(), "screen-sleep:") {
		t.Errorf("unexpected session idle get output: %q", out.String())
	}
	if !strings.Contains(out.String(), "screensaver:") {
		t.Errorf("unexpected session idle get output (missing screensaver): %q", out.String())
	}
}

type stubBattery struct {
	status domain.BatteryStatus
}

func (s stubBattery) Status() (domain.BatteryStatus, error) { return s.status, nil }

func TestPowerBatteryDecoupledFromPower(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Power = registry.New[domain.Power](domain.DomainPower)
	a.Battery = registry.New[domain.Battery](domain.DomainBattery)
	a.Battery.Register(registry.Factory[domain.Battery]{
		Name:     "sysfs",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Battery, error) {
			return stubBattery{
				status: domain.BatteryStatus{
					Backend:     "sysfs",
					PowerSource: domain.PowerSourceAC,
					Percent:     95,
					State:       domain.BatteryCharging,
				},
			}, nil
		},
	})

	root := a.NewRootCmd()
	root.SetArgs([]string{"power", "battery", "get"})
	if err := root.Execute(); err != nil {
		t.Fatalf("power battery get failed without Power backend: %v", err)
	}
	if !strings.Contains(out.String(), "95% (charging)") {
		t.Errorf("unexpected output: %q", out.String())
	}
}

func TestParentCommandsShowHelpWithoutSubcommand(t *testing.T) {
	t.Parallel()
	cmds := [][]string{
		{"config"},
		{"audio"},
		{"audio", "volume"},
		{"audio", "mute"},
		{"audio", "speaker"},
		{"audio", "mic"},
		{"display"},
		{"display", "monitor"},
		{"display", "profile"},
		{"display", "brightness"},
		{"session"},
		{"session", "idle"},
		{"session", "screensaver"},
		{"power"},
		{"power", "profile"},
		{"power", "battery"},
		{"bluetooth"},
		{"notify"},
		{"default-apps"},
		{"default-apps", "role"},
		{"default-apps", "mime"},
		{"default-dirs"},
		{"personalization"},
		{"personalization", "background"},
		{"personalization", "cursor"},
		{"audit"},
	}

	for _, args := range cmds {
		var out, errBuf bytes.Buffer
		a := New(config.Default(), "", nil, &out, &errBuf)
		a.Audio = registry.New[domain.Audio]("audio")
		a.Display = registry.New[domain.Display]("display")
		a.Backlight = registry.New[domain.Backlight]("backlight")
		a.Session = registry.New[domain.Session]("session")
		a.Power = registry.New[domain.Power]("power")
		a.Battery = registry.New[domain.Battery]("battery")
		a.Bluetooth = registry.New[domain.Bluetooth]("bluetooth")
		a.Notify = registry.New[domain.Notify]("notify")
		a.DefaultApps = registry.New[domain.DefaultApps]("default-apps")
		a.DefaultDirs = registry.New[domain.DefaultDirs]("default-dirs")
		a.Background = registry.New[domain.Background]("background")
		a.Cursor = registry.New[domain.Cursor]("cursor")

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
	t.Parallel()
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
		{"display", "brightness", "up"},
		{"display", "brightness", "down"},
		{"display", "brightness", "set", "+10%"},
		{"display", "brightness", "set", "-10%"},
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

func TestAudioVolumeConsistentJSON(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Audio = registry.New[domain.Audio]("audio")
	a.Audio.Register(registry.Factory[domain.Audio]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Audio, error) {
			return stubAudioNoSwitch{status: domain.AudioStatus{Volume: 55, Muted: true}}, nil
		},
	})

	for _, args := range [][]string{
		{"--json", "audio", "volume", "get"},
		{"--json", "audio", "volume", "set", "55%"},
		{"--json", "audio", "volume", "up", "5%"},
		{"--json", "audio", "volume", "down", "5%"},
	} {
		out.Reset()
		root := a.NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		var payload map[string]any
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode json for %v: %v", args, err)
		}
		if len(payload) != 1 || payload["volume"] != float64(55) {
			t.Errorf("unexpected JSON payload for %v: %v", args, payload)
		}
	}
}

func TestDisplayBrightnessConsistentJSON(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Backlight = registry.New[domain.Backlight]("backlight")
	a.Backlight.Register(registry.Factory[domain.Backlight]{
		Name:     "sysfs",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Backlight, error) {
			return stubBacklight{
				state: domain.BrightnessState{Backend: "sysfs", Device: "intel_backlight", Percent: 50, Raw: 500, Max: 1000},
			}, nil
		},
	})

	for _, args := range [][]string{
		{"--json", "display", "brightness", "get"},
		{"--json", "display", "brightness", "set", "50%"},
		{"--json", "display", "brightness", "up", "10%"},
		{"--json", "display", "brightness", "down", "10%"},
	} {
		out.Reset()
		root := a.NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		var payload domain.BrightnessState
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode json for %v: %v", args, err)
		}
		if payload.Percent != 50 || payload.Device != "intel_backlight" {
			t.Errorf("unexpected JSON payload for %v: %+v", args, payload)
		}
	}
}

func TestAudioSwitcherRequiredErrors(t *testing.T) {
	t.Parallel()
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
		{"audio", "mic", "list"},
		{"audio", "mic", "get"},
		{"audio", "mic", "set", "mic"},
		{"audio", "speaker", "set", "speakers"},
	} {
		root := a.NewRootCmd()
		root.SetArgs(args)
		err := root.Execute()
		if err == nil {
			t.Fatalf("expected error for %v with non-switching audio backend", args)
		}
		if !strings.Contains(err.Error(), `does not support switching devices or listing microphones`) {
			t.Errorf("unexpected error for %v: %v", args, err)
		}
	}
}

func TestNewRootCmdPreservesPresetFlagsAndAllowsOverride(t *testing.T) {
	t.Parallel()
	presetPath := filepath.Join(t.TempDir(), "preset.toml")
	overridePath := filepath.Join(t.TempDir(), "override.toml")

	var out, errBuf bytes.Buffer
	a := New(config.Default(), presetPath, nil, &out, &errBuf)
	a.JSONOutput = true
	a.NoColor = true
	a.ColorMode = "always"

	root := a.NewRootCmd()
	if a.ConfigPath != presetPath {
		t.Fatalf("ConfigPath clobbered by NewRootCmd: got %q, want %q", a.ConfigPath, presetPath)
	}
	if !a.JSONOutput {
		t.Fatal("JSONOutput clobbered by NewRootCmd")
	}
	if !a.NoColor {
		t.Fatal("NoColor clobbered by NewRootCmd")
	}
	if a.ColorMode != "always" {
		t.Fatalf("ColorMode clobbered by NewRootCmd: got %q, want %q", a.ColorMode, "always")
	}

	root.SetArgs([]string{"--config", overridePath, "--color", "never", "--json=false", "--no-color=false", "config", "path"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if a.ConfigPath != overridePath {
		t.Fatalf("ConfigPath override failed: got %q, want %q", a.ConfigPath, overridePath)
	}
	if a.ColorMode != "never" {
		t.Fatalf("ColorMode override failed: got %q, want %q", a.ColorMode, "never")
	}
	if a.JSONOutput || a.NoColor {
		t.Fatalf("bool flag overrides failed: JSONOutput=%v NoColor=%v", a.JSONOutput, a.NoColor)
	}
	if strings.TrimSpace(out.String()) != overridePath {
		t.Fatalf("config path stdout = %q, want %q", out.String(), overridePath)
	}
}

func TestHelpAndCompletionSkipBrokenConfig(t *testing.T) {
	t.Parallel()
	badCfg := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(badCfg, []byte("[invalid toml"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"--config", badCfg, "help"},
		{"--config", badCfg, "help", "audio"},
		{"--config", badCfg, "completion", "bash"},
		{"--config", badCfg, "completion", "zsh"},
		{"--config", badCfg, "completion", "fish"},
	} {
		var out, errBuf bytes.Buffer
		code := Run(args, &out, &errBuf)
		if code != 0 {
			t.Fatalf("Run(%v) exited %d, stderr: %s", args, code, errBuf.String())
		}
		if out.Len() == 0 {
			t.Errorf("Run(%v) produced empty stdout", args)
		}
	}

	// config show --raw skips parsing so malformed files can still be inspected,
	// while config show (text or --json) parses and reports errors on broken config.
	var out, errBuf bytes.Buffer
	if code := Run([]string{"--config", badCfg, "config", "show", "--raw"}, &out, &errBuf); code != 0 {
		t.Fatalf("config show --raw on broken config exited %d, stderr: %s", code, errBuf.String())
	}
	if out.String() != "[invalid toml" {
		t.Errorf("config show --raw stdout = %q, want raw broken config", out.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", badCfg, "config", "show", "--json", "--raw"}, &out, &errBuf); code != 0 {
		t.Fatalf("config show --json --raw on broken config exited %d, stderr: %s", code, errBuf.String())
	}
	var rawPayload map[string]string
	if err := json.Unmarshal(out.Bytes(), &rawPayload); err != nil {
		t.Fatalf("decode config show --json --raw: %v\n%s", err, out.String())
	}
	if rawPayload["path"] != badCfg || rawPayload["raw"] != "[invalid toml" {
		t.Errorf("unexpected raw json payload: %+v", rawPayload)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", badCfg, "config", "show"}, &out, &errBuf); code != 1 {
		t.Fatalf("config show on broken config exited %d, want 1", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", badCfg, "config", "show", "--json"}, &out, &errBuf); code != 1 {
		t.Fatalf("config show --json on broken config exited %d, want 1", code)
	}
}

func TestExplicitMissingConfigErrorsAndExitCodes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.toml")
	for _, args := range [][]string{
		{"--config", missing, "doctor"},
		{"--config", missing, "config", "show", "--json"},
		{"--config", missing, "config", "show"},
		{"--config", missing, "config", "show", "--raw"},
	} {
		var out, errBuf bytes.Buffer
		code := Run(args, &out, &errBuf)
		if code != 1 {
			t.Errorf("Run(%v) exited %d, want 1 (stderr: %s)", args, code, errBuf.String())
		}
	}

	// Default missing config returns merged defaults + env overrides for config show (text & --json),
	// while config show --raw hints to run `conf config init`.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CONF_BACKENDS_AUDIO", "pactl")
	var out, errBuf bytes.Buffer
	if code := Run([]string{"--json", "config", "show"}, &out, &errBuf); code != 0 {
		t.Fatalf("default missing config show --json exited %d, stderr: %s", code, errBuf.String())
	}
	var cfg config.Config
	if err := json.Unmarshal(out.Bytes(), &cfg); err != nil {
		t.Fatalf("decode default config show json: %v\n%s", err, out.String())
	}
	if got := cfg.BackendOverride("audio"); got != "pactl" {
		t.Errorf("audio override = %q, want pactl", got)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"config", "show"}, &out, &errBuf); code != 0 {
		t.Fatalf("default missing config show exited %d, stderr: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "[backends]\naudio = \"pactl\"\n") {
		t.Errorf("default missing config show stdout = %q, want merged backends.audio = pactl", out.String())
	}
	if !strings.Contains(out.String(), "[audit]\nenabled = true\n") {
		t.Errorf("default missing config show stdout = %q, want [audit] section", out.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"config", "show", "--raw"}, &out, &errBuf); code != 1 {
		t.Fatalf("default missing config show --raw exited %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "conf config init") {
		t.Errorf("expected init hint in stderr, got: %s", errBuf.String())
	}

	// CLI usage errors exit with code 2.
	for _, args := range [][]string{
		{"no-such-cmd"},
		{"audio", "no-such-sub"},
		{"--no-such-flag"},
		{"--color", "purple", "version"},
		{"version", "extra"},
		{"doctor", "--backend", "   "},
		{"doctor", "--backend", "=wpctl"},
		{"doctor", "--backend", "audio="},
		{"audio", "--backend", "nope", "volume", "get"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := Run(args, &out, &errBuf); code != 2 {
			t.Errorf("Run(%v) exited %d, want 2 (stderr: %s)", args, code, errBuf.String())
		}
	}
}

func TestSessionUsageExitCodes(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"session", "idle", "set"},
		{"session", "idle", "set", "10m", "--standby", "5m"},
		{"session", "idle", "set", "--standby", "10m", "--off", "5m"},
		{"session", "idle", "set", "soon"},
		{"session", "screensaver", "set", "soon"},
	} {
		var out, errBuf bytes.Buffer
		cfg := config.Default()
		cfg.Audit.Enabled = false
		a := New(cfg, "", nil, &out, &errBuf)
		a.Session = registry.New[domain.Session](domain.DomainSession)
		a.Session.Register(registry.Factory[domain.Session]{
			Name:     "xset",
			Priority: 100,
			Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
			New:      func() (domain.Session, error) { return stubSession{}, nil },
		})
		if code := a.Execute(args); code != 2 {
			t.Errorf("Execute(%v) exited %d, want 2 (stderr: %s)", args, code, errBuf.String())
		}
	}
}

func TestPersonalizationUsageExitCodes(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"personalization", "--backend", "feh"},
		{"personalization", "background", "set"},
		{"personalization", "background", "set", "--bg-color", "nope"},
		{"personalization", "background", "set", "--bg-color", "#1e1e2e", "--mode", "bogus"},
		{"personalization", "cursor", "set"},
		{"personalization", "cursor", "set", "--size", "0"},
		{"personalization", "cursor", "set", "--size", "999"},
	} {
		var out, errBuf bytes.Buffer
		cfg := config.Default()
		cfg.Audit.Enabled = false
		a := New(cfg, "", nil, &out, &errBuf)
		if code := a.Execute(args); code != 2 {
			t.Errorf("Execute(%v) exited %d, want 2 (stderr: %s)", args, code, errBuf.String())
		}
	}
}

func TestConfigShowMergedJSONAndRawFileAndNoArgs(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	rawTOML := "# user comment\n[backends]\naudio = \"pactl\"\n"
	if err := os.WriteFile(cfgPath, []byte(rawTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONF_DEFAULTS_BACKLIGHT", "amdgpu_bl0")

	var out, errBuf bytes.Buffer
	if code := Run([]string{"--config", cfgPath, "config", "show", "--raw"}, &out, &errBuf); code != 0 {
		t.Fatalf("config show --raw failed: %s", errBuf.String())
	}
	if out.String() != rawTOML {
		t.Fatalf("config show --raw stdout = %q, want raw %q", out.String(), rawTOML)
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", cfgPath, "config", "show"}, &out, &errBuf); code != 0 {
		t.Fatalf("config show failed: %s", errBuf.String())
	}
	parsedEffective, err := config.ParseString(out.String())
	if err != nil {
		t.Fatalf("config show output is not valid TOML: %v\n%s", err, out.String())
	}
	if parsedEffective.BackendOverride("audio") != "pactl" {
		t.Errorf("effective audio override = %q, want pactl", parsedEffective.BackendOverride("audio"))
	}
	if parsedEffective.GetDefault("backlight", "") != "amdgpu_bl0" {
		t.Errorf("effective backlight default = %q, want amdgpu_bl0", parsedEffective.GetDefault("backlight", ""))
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", cfgPath, "--json", "config", "show"}, &out, &errBuf); code != 0 {
		t.Fatalf("config show --json failed: %s", errBuf.String())
	}
	var cfg config.Config
	if err := json.Unmarshal(out.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config show json: %v\n%s", err, out.String())
	}
	if cfg.BackendOverride("audio") != "pactl" {
		t.Errorf("audio override = %q, want pactl", cfg.BackendOverride("audio"))
	}
	if cfg.GetDefault("backlight", "") != "amdgpu_bl0" {
		t.Errorf("backlight default = %q, want amdgpu_bl0", cfg.GetDefault("backlight", ""))
	}

	// config init --dry-run, --force, --force --dry-run
	initPath := filepath.Join(t.TempDir(), "sub", "config.toml")
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "config", "init", "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --dry-run failed: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "would create "+initPath) {
		t.Errorf("unexpected dry-run stdout: %q", out.String())
	}
	if _, err := os.Stat(initPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not create file, stat err=%v", err)
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "--json", "config", "init", "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --json --dry-run failed: %s", errBuf.String())
	}
	var initRes configInitResult
	if err := json.Unmarshal(out.Bytes(), &initRes); err != nil {
		t.Fatalf("decode init dry-run json: %v\n%s", err, out.String())
	}
	if initRes.Created != initPath || initRes.Overwrite || !initRes.DryRun {
		t.Errorf("unexpected init dry-run json: %+v", initRes)
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "config", "init"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init failed: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "created "+initPath) {
		t.Errorf("unexpected init stdout: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "config", "init"}, &out, &errBuf); code != 1 {
		t.Fatalf("second config init exited %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "--force") {
		t.Errorf("expected --force hint in stderr, got: %s", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "config", "init", "--force", "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --force --dry-run failed: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "would overwrite "+initPath) {
		t.Errorf("unexpected force dry-run stdout: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "--json", "config", "init", "--force", "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --json --force --dry-run failed: %s", errBuf.String())
	}
	initRes = configInitResult{}
	if err := json.Unmarshal(out.Bytes(), &initRes); err != nil {
		t.Fatalf("decode init force dry-run json: %v\n%s", err, out.String())
	}
	if initRes.Created != initPath || !initRes.Overwrite || !initRes.DryRun {
		t.Errorf("unexpected init force dry-run json: %+v", initRes)
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "config", "init", "--force"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --force failed: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "overwrote "+initPath) {
		t.Errorf("unexpected force init stdout: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--config", initPath, "--json", "config", "init", "--force"}, &out, &errBuf); code != 0 {
		t.Fatalf("config init --json --force failed: %s", errBuf.String())
	}
	initRes = configInitResult{}
	if err := json.Unmarshal(out.Bytes(), &initRes); err != nil {
		t.Fatalf("decode init force json: %v\n%s", err, out.String())
	}
	if initRes.Created != initPath || !initRes.Overwrite || initRes.DryRun {
		t.Errorf("unexpected init force json: %+v", initRes)
	}

	for _, args := range [][]string{
		{"doctor", "extra"},
		{"version", "extra"},
		{"config", "path", "extra"},
		{"config", "show", "extra"},
		{"config", "init", "extra"},
	} {
		out.Reset()
		errBuf.Reset()
		a := New(config.Default(), cfgPath, nil, &out, &errBuf)
		root := a.NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Errorf("expected error for extra arg in %v", args)
		}
	}
}

func TestKnownDomainsMatchesRegisteredDomains(t *testing.T) {
	t.Parallel()
	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	got := a.RegisteredDomains()
	want := config.KnownDomains()
	if len(got) != len(want) {
		t.Fatalf("RegisteredDomains=%v, KnownDomains=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("domain mismatch at %d: RegisteredDomains=%v, KnownDomains=%v", i, got, want)
		}
	}
}

func TestCommandTreeAndHelpOrdering(t *testing.T) {
	t.Parallel()
	runHelp := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		a := New(config.Default(), "", nil, &out, &out)
		root := a.NewRootCmd()
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append(args, "--help"))
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		return out.String()
	}

	parseSectionCommands := func(helpOut string, headers ...string) []string {
		lines := strings.Split(helpOut, "\n")
		headerSet := make(map[string]bool, len(headers))
		for _, h := range headers {
			headerSet[h] = true
		}
		var cmds []string
		inSection := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if headerSet[trimmed] {
				inSection = true
				continue
			}
			if inSection {
				if trimmed == "" {
					inSection = false
					continue
				}
				fields := strings.Fields(trimmed)
				if len(fields) > 0 {
					cmds = append(cmds, fields[0])
				}
			}
		}
		return cmds
	}

	rootHelp := runHelp()
	rootSections := []string{"Desktop Settings:", "Configuration & Diagnostics:", "Additional Commands:"}
	lastIdx := -1
	for _, sec := range rootSections {
		idx := strings.Index(rootHelp, sec)
		if idx == -1 {
			t.Fatalf("root --help missing section %q:\n%s", sec, rootHelp)
		}
		if idx <= lastIdx {
			t.Fatalf("root --help section %q out of order:\n%s", sec, rootHelp)
		}
		lastIdx = idx
	}

	var b strings.Builder
	b.WriteString("# root sections\n")
	for _, sec := range rootSections {
		cmds := parseSectionCommands(rootHelp, sec)
		b.WriteString(sec)
		for _, name := range cmds {
			b.WriteByte(' ')
			b.WriteString(name)
		}
		b.WriteByte('\n')
	}

	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	root := a.NewRootCmd()
	rootCmds := parseSectionCommands(rootHelp, rootSections...)

	findChild := func(parent *cobra.Command, name string) *cobra.Command {
		for _, sub := range parent.Commands() {
			if sub.Name() == name {
				return sub
			}
		}
		return nil
	}

	b.WriteString("\n# command tree\n")
	var walk func(cmd *cobra.Command, path []string)
	walk = func(cmd *cobra.Command, path []string) {
		helpOut := runHelp(path...)
		subOrder := parseSectionCommands(helpOut, "Available Commands:")
		b.WriteString(strings.Join(path, " "))
		if len(subOrder) > 0 {
			b.WriteString(": ")
			b.WriteString(strings.Join(subOrder, " "))
		}
		b.WriteByte('\n')
		for _, subName := range subOrder {
			sub := findChild(cmd, subName)
			if sub == nil {
				t.Fatalf("command %v listed in help as %q, but not found in Commands()", path, subName)
			}
			walk(sub, append(append([]string(nil), path...), subName))
		}
	}

	for _, name := range rootCmds {
		// Cobra lazily adds built-in help/completion commands during Execute();
		// record their top-level presence without recursing into their subtrees.
		if name == "help" || name == "completion" {
			b.WriteString(name)
			b.WriteByte('\n')
			continue
		}
		sub := findChild(root, name)
		if sub == nil {
			t.Fatalf("root command %q listed in help, but not found in root.Commands()", name)
		}
		walk(sub, []string{name})
	}

	assertGolden(t, "command_tree.golden", b.String())
}

func TestWifiBackendsRegistered(t *testing.T) {
	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	report := a.Wifi.Inspect("")
	if report.Domain != domain.DomainWifi {
		t.Fatalf("domain = %q, want %q", report.Domain, domain.DomainWifi)
	}

	want := []struct {
		name     string
		priority int
	}{
		{name: "networkmanager", priority: 120},
		{name: "iwd", priority: 110},
	}
	if len(report.Backends) != len(want) {
		t.Fatalf("wifi backends = %+v, want %v", report.Backends, want)
	}
	for i, w := range want {
		got := report.Backends[i]
		if got.Name != w.name || got.Priority != w.priority {
			t.Errorf("backend[%d] = %s (priority %d), want %s (priority %d)", i, got.Name, got.Priority, w.name, w.priority)
		}
	}
}
