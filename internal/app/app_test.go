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

func TestCanonicalCommandTree(t *testing.T) {
	a := New(config.Default(), "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	root := a.NewRootCmd()

	valid := []struct {
		args []string
		want string
	}{
		{[]string{"audio", "volume", "get"}, "get"},
		{[]string{"audio", "volume", "set"}, "set"},
		{[]string{"audio", "volume", "up"}, "up"},
		{[]string{"audio", "volume", "down"}, "down"},
		{[]string{"audio", "mute", "toggle"}, "toggle"},
		{[]string{"audio", "speaker", "list"}, "list"},
		{[]string{"audio", "speaker", "get"}, "get"},
		{[]string{"audio", "speaker", "set"}, "set"},
		{[]string{"audio", "mic", "list"}, "list"},
		{[]string{"audio", "mic", "get"}, "get"},
		{[]string{"audio", "mic", "set"}, "set"},
		{[]string{"display", "monitor", "list"}, "list"},
		{[]string{"display", "arrange"}, "arrange"},
		{[]string{"display", "profile", "list"}, "list"},
		{[]string{"display", "profile", "get"}, "get"},
		{[]string{"display", "profile", "apply"}, "apply"},
		{[]string{"display", "profile", "auto"}, "auto"},
		{[]string{"display", "profile", "save"}, "save"},
		{[]string{"display", "profile", "remove"}, "remove"},
		{[]string{"display", "brightness", "get"}, "get"},
		{[]string{"display", "brightness", "set"}, "set"},
		{[]string{"display", "brightness", "up"}, "up"},
		{[]string{"display", "brightness", "down"}, "down"},
		{[]string{"session", "idle", "get"}, "get"},
		{[]string{"session", "idle", "on"}, "on"},
		{[]string{"session", "idle", "off"}, "off"},
		{[]string{"session", "idle", "toggle"}, "toggle"},
		{[]string{"session", "idle", "set"}, "set"},
		{[]string{"session", "screensaver", "get"}, "get"},
		{[]string{"session", "screensaver", "on"}, "on"},
		{[]string{"session", "screensaver", "off"}, "off"},
		{[]string{"session", "screensaver", "toggle"}, "toggle"},
		{[]string{"session", "screensaver", "set"}, "set"},
		{[]string{"pointer", "list"}, "list"},
		{[]string{"pointer", "touchpad", "toggle"}, "toggle"},
		{[]string{"pointer", "option", "list"}, "list"},
		{[]string{"pointer", "option", "get"}, "get"},
		{[]string{"pointer", "option", "set"}, "set"},
		{[]string{"pointer", "option", "toggle"}, "toggle"},
		{[]string{"keyboard", "layout", "list"}, "list"},
		{[]string{"keyboard", "layout", "get"}, "get"},
		{[]string{"keyboard", "layout", "set"}, "set"},
		{[]string{"keyboard", "option", "list"}, "list"},
		{[]string{"keyboard", "option", "available"}, "available"},
		{[]string{"keyboard", "option", "add"}, "add"},
		{[]string{"keyboard", "option", "remove"}, "remove"},
		{[]string{"keyboard", "option", "toggle"}, "toggle"},
		{[]string{"keyboard", "option", "set"}, "set"},
		{[]string{"keyboard", "option", "clear"}, "clear"},
		{[]string{"keyboard", "repeat", "get"}, "get"},
		{[]string{"keyboard", "repeat", "set"}, "set"},
		{[]string{"power", "profile", "list"}, "list"},
		{[]string{"power", "profile", "get"}, "get"},
		{[]string{"power", "profile", "set"}, "set"},
		{[]string{"power", "battery", "get"}, "get"},
		{[]string{"power", "battery", "list"}, "list"},
		{[]string{"bluetooth", "get"}, "get"},
		{[]string{"bluetooth", "on"}, "on"},
		{[]string{"bluetooth", "off"}, "off"},
		{[]string{"bluetooth", "toggle"}, "toggle"},
		{[]string{"notify", "get"}, "get"},
		{[]string{"notify", "pause"}, "pause"},
		{[]string{"notify", "resume"}, "resume"},
		{[]string{"notify", "toggle"}, "toggle"},
		{[]string{"notify", "clear"}, "clear"},
		{[]string{"default-apps", "role", "list"}, "list"},
		{[]string{"default-apps", "role", "get"}, "get"},
		{[]string{"default-apps", "role", "set"}, "set"},
		{[]string{"default-apps", "role", "unset"}, "unset"},
		{[]string{"default-apps", "mime"}, "mime"},
		{[]string{"default-apps", "mime", "list"}, "list"},
		{[]string{"default-apps", "mime", "get"}, "get"},
		{[]string{"default-apps", "mime", "set"}, "set"},
		{[]string{"default-apps", "mime", "unset"}, "unset"},
		{[]string{"default-dirs", "list"}, "list"},
		{[]string{"default-dirs", "get"}, "get"},
		{[]string{"default-dirs", "set"}, "set"},
		{[]string{"default-dirs", "unset"}, "unset"},
		{[]string{"personalization", "background", "get"}, "get"},
		{[]string{"personalization", "background", "set"}, "set"},
		{[]string{"personalization", "cursor", "list"}, "list"},
		{[]string{"personalization", "cursor", "get"}, "get"},
		{[]string{"personalization", "cursor", "set"}, "set"},
		{[]string{"audit", "list"}, "list"},
		{[]string{"audit", "path"}, "path"},
		{[]string{"audit", "clear"}, "clear"},
	}

	for _, tc := range valid {
		cmd, _, err := root.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v) returned error: %v", tc.args, err)
		}
		if cmd.Name() != tc.want {
			t.Errorf("Find(%v) = %q, want %q", tc.args, cmd.Name(), tc.want)
		}
	}
}

func TestLegacyAliasesRemoved(t *testing.T) {
	removed := [][]string{
		{"sound"},
		{"audio", "vol"},
		{"audio", "sink"},
		{"audio", "source"},
		{"audio", "outputs"},
		{"audio", "sinks"},
		{"audio", "inputs"},
		{"audio", "sources"},
		{"audio", "set-output"},
		{"audio", "set-sink"},
		{"audio", "set-input"},
		{"audio", "set-source"},
		{"audio", "status"},
		{"audio", "mute", "status"},
		{"display", "status"},
		{"display", "output"},
		{"display", "monitors"},
		{"display", "outputs"},
		{"display", "profiles"},
		{"display", "profile", "change"},
		{"display", "sleep"},
		{"display", "dpms"},
		{"display", "screensaver"},
		{"session", "status"},
		{"session", "sleep"},
		{"session", "screen-off"},
		{"input", "list"},
		{"input", "touchpad"},
		{"input", "device"},
		{"input", "keyboard", "get"},
		{"input", "keyboard", "status"},
		{"power", "status"},
		{"power", "profile", "status"},
		{"network"},
		{"net"},
		{"bt"},
		{"bluetooth", "status"},
		{"notifications"},
		{"notify", "status"},
		{"notify", "paused"},
		{"notify", "dnd"},
		{"notify", "pause", "status"},
		{"notify", "pause", "on"},
		{"notify", "close"},
		{"bluetooth", "power"},
		{"audio", "output"},
		{"audio", "input"},
		{"display", "layout"},
		{"input"},
		{"pointer", "prop"},
		{"keyboard", "options"},
		{"keyboard", "option", "get"},
		{"default-apps", "list"},
		{"default-apps", "get"},
		{"default-apps", "set"},
		{"default-apps", "unset"},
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
	jargon := []string{"sink", "source", "dpms", "xset", "xkb", "xinput", "autorandr", "daemon"}
	cmds := [][]string{
		{"--help"},
		{"config", "--help"},
		{"audio", "--help"},
		{"audio", "volume", "--help"},
		{"audio", "mute", "--help"},
		{"audio", "speaker", "--help"},
		{"audio", "mic", "--help"},
		{"display", "--help"},
		{"display", "monitor", "--help"},
		{"display", "arrange", "--help"},
		{"display", "profile", "--help"},
		{"display", "brightness", "--help"},
		{"session", "--help"},
		{"session", "idle", "--help"},
		{"session", "screensaver", "--help"},
		{"pointer", "--help"},
		{"pointer", "touchpad", "--help"},
		{"pointer", "option", "--help"},
		{"keyboard", "--help"},
		{"keyboard", "layout", "--help"},
		{"keyboard", "option", "--help"},
		{"keyboard", "repeat", "--help"},
		{"power", "--help"},
		{"power", "profile", "--help"},
		{"power", "battery", "--help"},
		{"notify", "--help"},
		{"bluetooth", "--help"},
		{"default-apps", "--help"},
		{"default-apps", "role", "--help"},
		{"default-apps", "role", "list", "--help"},
		{"default-apps", "role", "get", "--help"},
		{"default-apps", "role", "set", "--help"},
		{"default-apps", "role", "unset", "--help"},
		{"default-apps", "mime", "--help"},
		{"default-apps", "mime", "list", "--help"},
		{"default-apps", "mime", "get", "--help"},
		{"default-apps", "mime", "set", "--help"},
		{"default-apps", "mime", "unset", "--help"},
		{"default-dirs", "--help"},
		{"default-dirs", "list", "--help"},
		{"default-dirs", "get", "--help"},
		{"default-dirs", "set", "--help"},
		{"default-dirs", "unset", "--help"},
		{"personalization", "--help"},
		{"personalization", "background", "--help"},
		{"personalization", "background", "get", "--help"},
		{"personalization", "background", "set", "--help"},
		{"personalization", "cursor", "--help"},
		{"personalization", "cursor", "list", "--help"},
		{"personalization", "cursor", "get", "--help"},
		{"personalization", "cursor", "set", "--help"},
		{"audit", "--help"},
		{"audit", "list", "--help"},
		{"audit", "path", "--help"},
		{"audit", "clear", "--help"},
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
		lower := strings.ToLower(out.String())
		for _, term := range jargon {
			if strings.Contains(lower, term) {
				t.Errorf("help for %v contains jargon %q:\n%s", args, term, out.String())
			}
		}
	}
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
		if len(payload.Domains) != 14 {
			t.Fatalf("expected 14 domains in doctor report, got %d", len(payload.Domains))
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

func TestKeyboardDecoupledFromPointer(t *testing.T) {
	var out, errBuf bytes.Buffer
	a := New(config.Default(), "", nil, &out, &errBuf)
	a.Pointer = registry.New[domain.Pointer]("pointer")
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
	root.SetArgs([]string{"keyboard", "layout", "get"})
	if err := root.Execute(); err != nil {
		t.Fatalf("keyboard layout get failed without Pointer backend: %v", err)
	}
	want := "layout=us variant=intl"
	if !strings.Contains(out.String(), want) {
		t.Errorf("stdout = %q, want substring %q", out.String(), want)
	}
}

type stubBattery struct {
	status domain.BatteryStatus
}

func (s stubBattery) Status() (domain.BatteryStatus, error) { return s.status, nil }

func TestPowerBatteryDecoupledFromPower(t *testing.T) {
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
		{"pointer"},
		{"pointer", "touchpad"},
		{"pointer", "option"},
		{"keyboard"},
		{"keyboard", "layout"},
		{"keyboard", "option"},
		{"keyboard", "repeat"},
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
		a.Pointer = registry.New[domain.Pointer]("pointer")
		a.Keyboard = registry.New[domain.Keyboard]("keyboard")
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
	for _, args := range [][]string{
		{"session", "idle", "set"},
		{"session", "idle", "set", "10m", "--standby", "5m"},
		{"session", "idle", "set", "--standby", "10m", "--off", "5m"},
		{"session", "idle", "set", "soon"},
		{"session", "screensaver", "set", "soon"},
	} {
		var out, errBuf bytes.Buffer
		a := New(config.Default(), "", nil, &out, &errBuf)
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
		a := New(config.Default(), "", nil, &out, &errBuf)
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

func TestHelpCommandOrdering(t *testing.T) {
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

	assertSliceEqual := func(label string, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", label, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s[%d]: got %q, want %q (all got=%v, want=%v)", label, i, got[i], want[i], got, want)
			}
		}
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
	wantRootCmds := []string{
		"audio", "display", "session", "pointer", "keyboard", "power", "bluetooth", "notify", "default-apps", "default-dirs", "personalization",
		"doctor", "config", "audit",
		"version", "help", "completion",
	}
	assertSliceEqual("root", parseSectionCommands(rootHelp, rootSections...), wantRootCmds)

	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"config"}, []string{"show", "path", "init"}},
		{[]string{"audio"}, []string{"volume", "mute", "speaker", "mic"}},
		{[]string{"audio", "volume"}, []string{"get", "set", "up", "down"}},
		{[]string{"audio", "mute"}, []string{"get", "on", "off", "toggle"}},
		{[]string{"audio", "speaker"}, []string{"list", "get", "set"}},
		{[]string{"audio", "mic"}, []string{"list", "get", "set"}},
		{[]string{"display"}, []string{"monitor", "arrange", "profile", "brightness"}},
		{[]string{"display", "brightness"}, []string{"get", "set", "up", "down"}},
		{[]string{"display", "profile"}, []string{"list", "get", "apply", "auto", "save", "remove"}},
		{[]string{"session"}, []string{"idle", "screensaver"}},
		{[]string{"session", "idle"}, []string{"get", "on", "off", "toggle", "set"}},
		{[]string{"session", "screensaver"}, []string{"get", "on", "off", "toggle", "set"}},
		{[]string{"pointer"}, []string{"list", "touchpad", "option"}},
		{[]string{"keyboard"}, []string{"layout", "option", "repeat"}},
		{[]string{"keyboard", "layout"}, []string{"list", "get", "set"}},
		{[]string{"keyboard", "option"}, []string{"list", "available", "add", "remove", "toggle", "set", "clear"}},
		{[]string{"power"}, []string{"profile", "battery"}},
		{[]string{"power", "battery"}, []string{"get", "list"}},
		{[]string{"notify"}, []string{"get", "pause", "resume", "toggle", "clear"}},
		{[]string{"default-apps"}, []string{"role", "mime"}},
		{[]string{"default-apps", "role"}, []string{"list", "get", "set", "unset"}},
		{[]string{"default-apps", "mime"}, []string{"list", "get", "set", "unset"}},
		{[]string{"default-dirs"}, []string{"list", "get", "set", "unset"}},
		{[]string{"personalization"}, []string{"background", "cursor"}},
		{[]string{"personalization", "background"}, []string{"get", "set"}},
		{[]string{"personalization", "cursor"}, []string{"list", "get", "set"}},
		{[]string{"audit"}, []string{"list", "path", "clear"}},
	}

	for _, tc := range cases {
		helpOut := runHelp(tc.args...)
		got := parseSectionCommands(helpOut, "Available Commands:")
		assertSliceEqual(strings.Join(tc.args, " "), got, tc.want)
	}
}
