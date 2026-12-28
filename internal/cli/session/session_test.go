package session_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/session"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeSession struct {
	state domain.SessionState

	lastSleepMode       string
	lastTimeouts        *domain.SleepTimeouts
	lastScreenSaverMode string
}

func (f *fakeSession) Status() (domain.SessionState, error) {
	return f.state, nil
}

func (f *fakeSession) SetSleep(mode string) (domain.SessionState, error) {
	f.lastSleepMode = mode
	switch mode {
	case "on":
		f.state.Enabled = true
	case "off":
		f.state.Enabled = false
	case "toggle":
		f.state.Enabled = !f.state.Enabled
	}
	return f.state, nil
}

func (f *fakeSession) SetSleepTimeouts(t domain.SleepTimeouts) (domain.SessionState, error) {
	cp := t
	f.lastTimeouts = &cp
	if t.StandbySec != nil {
		f.state.StandbySec = *t.StandbySec
	}
	if t.SuspendSec != nil {
		f.state.SuspendSec = *t.SuspendSec
	}
	if t.OffSec != nil {
		f.state.OffSec = *t.OffSec
	}
	f.state.Enabled = f.state.StandbySec > 0 || f.state.SuspendSec > 0 || f.state.OffSec > 0
	return f.state, nil
}

func (f *fakeSession) SetScreenSaver(mode string) (domain.SessionState, error) {
	f.lastScreenSaverMode = mode
	switch mode {
	case "on":
		f.state.ScreenSaver = true
	case "off":
		f.state.ScreenSaver = false
	case "toggle":
		f.state.ScreenSaver = !f.state.ScreenSaver
	}
	return f.state, nil
}

func newSessionEnv(fs *fakeSession, jsonOut bool) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Session]("session")
	reg.Register(registry.Factory[domain.Session]{
		Name: "fake-session",
		New:  func() (domain.Session, error) { return fs, nil },
	})
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Session:    reg,
	}, &stdout, &stderr
}

func TestSleepCommands(t *testing.T) {
	cases := []struct {
		name     string
		initial  domain.SessionState
		action   string
		wantMode string
		wantOn   bool
		wantText string
	}{
		{
			name:     "get_on",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 600, SuspendSec: 900, OffSec: 1200},
			action:   "get",
			wantOn:   true,
			wantText: "screen sleep: on (standby=600s suspend=900s off=1200s)",
		},
		{
			name:     "get_off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false},
			action:   "get",
			wantOn:   false,
			wantText: "screen sleep: off",
		},
		{
			name:     "on",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 300, SuspendSec: 600, OffSec: 900},
			action:   "on",
			wantMode: "on",
			wantOn:   true,
			wantText: "screen sleep: on (standby=300s suspend=600s off=900s)",
		},
		{
			name:     "off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true},
			action:   "off",
			wantMode: "off",
			wantOn:   false,
			wantText: "screen sleep: off",
		},
		{
			name:     "toggle_on_to_off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   false,
			wantText: "screen sleep: off",
		},
		{
			name:     "toggle_off_to_on",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 120, SuspendSec: 240, OffSec: 360},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   true,
			wantText: "screen sleep: on (standby=120s suspend=240s off=360s)",
		},
	}

	for _, tc := range cases {
		for _, jsonOut := range []bool{false, true} {
			mode := "text"
			if jsonOut {
				mode = "json"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"sleep", tc.action})
				if err := cmd.Execute(); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if fs.lastSleepMode != tc.wantMode {
					t.Fatalf("SetSleep mode = %q, want %q", fs.lastSleepMode, tc.wantMode)
				}
				if !jsonOut {
					if got := strings.TrimSpace(stdout.String()); got != tc.wantText {
						t.Fatalf("stdout = %q, want %q", got, tc.wantText)
					}
					return
				}
				var got domain.SessionState
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
					t.Fatalf("invalid json %q: %v", stdout.String(), err)
				}
				if got.Enabled != tc.wantOn || got.Backend != tc.initial.Backend {
					t.Fatalf("got state = %+v, want enabled=%v backend=%s", got, tc.wantOn, tc.initial.Backend)
				}
			})
		}
	}
}

func TestScreenSaverCommands(t *testing.T) {
	cases := []struct {
		name     string
		initial  domain.SessionState
		action   string
		wantMode string
		wantOn   bool
		wantText string
	}{
		{
			name:     "get_on",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			action:   "get",
			wantOn:   true,
			wantText: "screensaver: on",
		},
		{
			name:     "get_off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			action:   "get",
			wantOn:   false,
			wantText: "screensaver: off",
		},
		{
			name:     "on",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			action:   "on",
			wantMode: "on",
			wantOn:   true,
			wantText: "screensaver: on",
		},
		{
			name:     "off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			action:   "off",
			wantMode: "off",
			wantOn:   false,
			wantText: "screensaver: off",
		},
		{
			name:     "toggle_on_to_off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   false,
			wantText: "screensaver: off",
		},
		{
			name:     "toggle_off_to_on",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   true,
			wantText: "screensaver: on",
		},
	}

	for _, tc := range cases {
		for _, jsonOut := range []bool{false, true} {
			mode := "text"
			if jsonOut {
				mode = "json"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"screensaver", tc.action})
				if err := cmd.Execute(); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if fs.lastScreenSaverMode != tc.wantMode {
					t.Fatalf("SetScreenSaver mode = %q, want %q", fs.lastScreenSaverMode, tc.wantMode)
				}
				if !jsonOut {
					if got := strings.TrimSpace(stdout.String()); got != tc.wantText {
						t.Fatalf("stdout = %q, want %q", got, tc.wantText)
					}
					return
				}
				var got domain.SessionState
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
					t.Fatalf("invalid json %q: %v", stdout.String(), err)
				}
				if got.ScreenSaver != tc.wantOn || got.Backend != tc.initial.Backend {
					t.Fatalf("got state = %+v, want screensaver=%v backend=%s", got, tc.wantOn, tc.initial.Backend)
				}
			})
		}
	}
}

func TestScreenOffCommands(t *testing.T) {
	cases := []struct {
		name     string
		initial  domain.SessionState
		args     []string
		wantText string
		wantOff  int
		wantOn   bool
		wantErr  bool
	}{
		{
			name:     "get_off_only",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600},
			args:     []string{"screen-off", "get"},
			wantText: "screen-off: on (after 10m)",
			wantOff:  600,
			wantOn:   true,
		},
		{
			name:     "get_disabled",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, OffSec: 600},
			args:     []string{"screen-off", "get"},
			wantText: "screen-off: off",
			wantOff:  600,
			wantOn:   false,
		},
		{
			name:     "get_multi_stage",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 300, SuspendSec: 600, OffSec: 900},
			args:     []string{"screen-off", "get"},
			wantText: "screen-off: on (standby 5m, suspend 10m, off 15m)",
			wantOff:  900,
			wantOn:   true,
		},
		{
			name:     "get_no_timeout",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true},
			args:     []string{"screen-off", "get"},
			wantText: "screen-off: on (no timeout)",
			wantOff:  0,
			wantOn:   true,
		},
		{
			name:     "set_duration",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 120, SuspendSec: 240, OffSec: 360},
			args:     []string{"screen-off", "set", "10m"},
			wantText: "screen-off: on (after 10m)",
			wantOff:  600,
			wantOn:   true,
		},
		{
			name:     "set_seconds",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false},
			args:     []string{"screen-off", "set", "90"},
			wantText: "screen-off: on (after 1m30s)",
			wantOff:  90,
			wantOn:   true,
		},
		{
			name:     "set_zero_disables",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600},
			args:     []string{"screen-off", "set", "0"},
			wantText: "screen-off: off",
			wantOff:  0,
			wantOn:   false,
		},
		{
			name:    "set_negative_error",
			initial: domain.SessionState{Backend: "fake-session"},
			args:    []string{"screen-off", "set", "-5m"},
			wantErr: true,
		},
		{
			name:    "set_subsecond_error",
			initial: domain.SessionState{Backend: "fake-session"},
			args:    []string{"screen-off", "set", "1500ms"},
			wantErr: true,
		},
		{
			name:    "set_invalid_error",
			initial: domain.SessionState{Backend: "fake-session"},
			args:    []string{"screen-off", "set", "soon"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		for _, jsonOut := range []bool{false, true} {
			mode := "text"
			if jsonOut {
				mode = "json"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs(tc.args)
				err := cmd.Execute()
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got nil")
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !jsonOut {
					if got := strings.TrimSpace(stdout.String()); got != tc.wantText {
						t.Fatalf("stdout = %q, want %q", got, tc.wantText)
					}
					return
				}
				var got domain.SessionState
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
					t.Fatalf("invalid json %q: %v", stdout.String(), err)
				}
				if got.Enabled != tc.wantOn || got.OffSec != tc.wantOff {
					t.Fatalf("got state = %+v, want enabled=%v off=%d", got, tc.wantOn, tc.wantOff)
				}
			})
		}
	}
}

func TestIdleCommands(t *testing.T) {
	t.Run("get_text", func(t *testing.T) {
		fs := &fakeSession{state: domain.SessionState{
			Backend:     "fake-session",
			Enabled:     true,
			StandbySec:  300,
			SuspendSec:  600,
			OffSec:      900,
			ScreenSaver: true,
		}}
		env, stdout, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SetArgs([]string{"idle", "get"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "screen-off: on (standby 5m, suspend 10m, off 15m)\nscreensaver: on"
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Fatalf("stdout = %q, want %q", got, want)
		}
	})

	t.Run("set_partial_json", func(t *testing.T) {
		fs := &fakeSession{state: domain.SessionState{
			Backend:    "fake-session",
			Enabled:    false,
			StandbySec: 300,
			SuspendSec: 600,
			OffSec:     900,
		}}
		env, stdout, _ := newSessionEnv(fs, true)
		cmd := session.New(env)
		cmd.SetArgs([]string{"idle", "set", "--off", "20m"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fs.lastTimeouts == nil || fs.lastTimeouts.StandbySec != nil || fs.lastTimeouts.SuspendSec != nil || fs.lastTimeouts.OffSec == nil || *fs.lastTimeouts.OffSec != 1200 {
			t.Fatalf("unexpected timeouts passed: %+v", fs.lastTimeouts)
		}
		var got domain.SessionState
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("invalid json %q: %v", stdout.String(), err)
		}
		if !got.Enabled || got.StandbySec != 300 || got.SuspendSec != 600 || got.OffSec != 1200 {
			t.Fatalf("got state = %+v", got)
		}
	})

	t.Run("set_all_flags", func(t *testing.T) {
		fs := &fakeSession{state: domain.SessionState{Backend: "fake-session"}}
		env, stdout, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SetArgs([]string{"idle", "set", "--standby", "5m", "--suspend", "10m", "--off", "1h"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "screen-off: on (standby 5m, suspend 10m, off 1h)\nscreensaver: off"
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Fatalf("stdout = %q, want %q", got, want)
		}
	})

	t.Run("set_no_flags_error", func(t *testing.T) {
		fs := &fakeSession{state: domain.SessionState{Backend: "fake-session"}}
		env, _, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"idle", "set"})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("expected error when no flags given")
		}
	})
}
