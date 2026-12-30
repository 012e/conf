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

	lastSleepMode          string
	lastTimeouts           *domain.SleepTimeouts
	lastScreenSaverMode    string
	lastScreenSaverTimeout *int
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
	standby := f.state.StandbySec
	suspend := f.state.SuspendSec
	off := f.state.OffSec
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
		return f.state, err
	}
	f.state.StandbySec = standby
	f.state.SuspendSec = suspend
	f.state.OffSec = off
	f.state.Enabled = standby > 0 || suspend > 0 || off > 0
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

func (f *fakeSession) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 {
		return f.state, domain.ValidateSleepTimeouts(0, 0, sec)
	}
	cp := sec
	f.lastScreenSaverTimeout = &cp
	f.state.ScreenSaverSec = sec
	f.state.ScreenSaver = sec > 0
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

func TestSubcommandOrderAndShort(t *testing.T) {
	t.Parallel()
	fs := &fakeSession{}
	env, _, _ := newSessionEnv(fs, false)
	cmd := session.New(env)

	if want := "Manage idle screen sleep and screensaver"; cmd.Short != want {
		t.Fatalf("Short = %q, want %q", cmd.Short, want)
	}
	subs := cmd.Commands()
	if len(subs) != 2 {
		t.Fatalf("subcommands count = %d, want 2", len(subs))
	}
	if subs[0].Name() != "idle" || subs[1].Name() != "screensaver" {
		t.Fatalf("subcommands = [%s, %s], want [idle, screensaver]", subs[0].Name(), subs[1].Name())
	}
}

func TestIdleSwitchCommands(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		initial  domain.SessionState
		action   string
		wantMode string
		wantOn   bool
		wantText string
	}{
		{
			name:     "get_single_stage_off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600, ScreenSaver: false},
			action:   "get",
			wantOn:   true,
			wantText: "screen-sleep: on (off 10m)\nscreensaver: off",
		},
		{
			name:     "get_multi_stage_with_ss_timeout",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 300, SuspendSec: 600, OffSec: 900, ScreenSaver: true, ScreenSaverSec: 600},
			action:   "get",
			wantOn:   true,
			wantText: "screen-sleep: on (standby 5m, suspend 10m, off 15m)\nscreensaver: on (after 10m)",
		},
		{
			name:     "get_standby_and_off_ss_no_timeout",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 300, OffSec: 900, ScreenSaver: true},
			action:   "get",
			wantOn:   true,
			wantText: "screen-sleep: on (standby 5m, off 15m)\nscreensaver: on",
		},
		{
			name:     "get_no_timeouts",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true},
			action:   "get",
			wantOn:   true,
			wantText: "screen-sleep: on (no timeouts)\nscreensaver: off",
		},
		{
			name:     "get_disabled",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, OffSec: 600},
			action:   "get",
			wantOn:   false,
			wantText: "screen-sleep: off\nscreensaver: off",
		},
		{
			name:     "on",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 300, SuspendSec: 600, OffSec: 900},
			action:   "on",
			wantMode: "on",
			wantOn:   true,
			wantText: "screen-sleep: on (standby 5m, suspend 10m, off 15m)\nscreensaver: off",
		},
		{
			name:     "off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600},
			action:   "off",
			wantMode: "off",
			wantOn:   false,
			wantText: "screen-sleep: off\nscreensaver: off",
		},
		{
			name:     "toggle_on_to_off",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   false,
			wantText: "screen-sleep: off\nscreensaver: off",
		},
		{
			name:     "toggle_off_to_on",
			initial:  domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 120, SuspendSec: 240, OffSec: 360},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   true,
			wantText: "screen-sleep: on (standby 2m, suspend 4m, off 6m)\nscreensaver: off",
		},
	}

	for _, tc := range cases {
		for _, jsonOut := range []bool{false, true} {
			mode := "text"
			if jsonOut {
				mode = "json"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				t.Parallel()
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"idle", tc.action})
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
				if got.Enabled != tc.wantOn || got.Backend != tc.initial.Backend ||
					got.StandbySec != tc.initial.StandbySec || got.SuspendSec != tc.initial.SuspendSec ||
					got.OffSec != tc.initial.OffSec || got.ScreenSaver != tc.initial.ScreenSaver ||
					got.ScreenSaverSec != tc.initial.ScreenSaverSec {
					t.Fatalf("got state = %+v, want enabled=%v with initial timeouts", got, tc.wantOn)
				}
			})
		}
	}
}

func TestIdleSetPositional(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		initial     domain.SessionState
		arg         string
		wantOn      bool
		wantStandby int
		wantSuspend int
		wantOff     int
		wantText    string
	}{
		{
			name:        "duration_clears_standby_and_suspend",
			initial:     domain.SessionState{Backend: "fake-session", Enabled: false, StandbySec: 120, SuspendSec: 240, OffSec: 360},
			arg:         "10m",
			wantOn:      true,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     600,
			wantText:    "screen-sleep: on (off 10m)\nscreensaver: off",
		},
		{
			name:        "seconds",
			initial:     domain.SessionState{Backend: "fake-session", StandbySec: 60},
			arg:         "90",
			wantOn:      true,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     90,
			wantText:    "screen-sleep: on (off 1m30s)\nscreensaver: off",
		},
		{
			name:        "zero_disables",
			initial:     domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 120, SuspendSec: 240, OffSec: 600},
			arg:         "0",
			wantOn:      false,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     0,
			wantText:    "screen-sleep: off\nscreensaver: off",
		},
		{
			name:        "off_disables",
			initial:     domain.SessionState{Backend: "fake-session", Enabled: true, StandbySec: 120, OffSec: 600},
			arg:         "OFF",
			wantOn:      false,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     0,
			wantText:    "screen-sleep: off\nscreensaver: off",
		},
		{
			name:        "never_disables",
			initial:     domain.SessionState{Backend: "fake-session", Enabled: true, OffSec: 600},
			arg:         "Never",
			wantOn:      false,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     0,
			wantText:    "screen-sleep: off\nscreensaver: off",
		},
		{
			name:        "hours_and_minutes",
			initial:     domain.SessionState{Backend: "fake-session"},
			arg:         "1h",
			wantOn:      true,
			wantStandby: 0,
			wantSuspend: 0,
			wantOff:     3600,
			wantText:    "screen-sleep: on (off 1h)\nscreensaver: off",
		},
	}

	for _, tc := range cases {
		for _, jsonOut := range []bool{false, true} {
			mode := "text"
			if jsonOut {
				mode = "json"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				t.Parallel()
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"idle", "set", tc.arg})
				if err := cmd.Execute(); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if fs.lastTimeouts == nil ||
					fs.lastTimeouts.StandbySec == nil || *fs.lastTimeouts.StandbySec != 0 ||
					fs.lastTimeouts.SuspendSec == nil || *fs.lastTimeouts.SuspendSec != 0 ||
					fs.lastTimeouts.OffSec == nil || *fs.lastTimeouts.OffSec != tc.wantOff {
					t.Fatalf("unexpected timeouts passed: %+v", fs.lastTimeouts)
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
				if got.Enabled != tc.wantOn || got.StandbySec != tc.wantStandby || got.SuspendSec != tc.wantSuspend || got.OffSec != tc.wantOff {
					t.Fatalf("got state = %+v, want enabled=%v standby=%d suspend=%d off=%d", got, tc.wantOn, tc.wantStandby, tc.wantSuspend, tc.wantOff)
				}
			})
		}
	}
}

func TestIdleSetFlags(t *testing.T) {
	t.Parallel()
	t.Run("all_flags_text", func(t *testing.T) {
		t.Parallel()
		fs := &fakeSession{state: domain.SessionState{Backend: "fake-session"}}
		env, stdout, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SetArgs([]string{"idle", "set", "--standby", "5m", "--suspend", "10m", "--off", "1h"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "screen-sleep: on (standby 5m, suspend 10m, off 1h)\nscreensaver: off"
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Fatalf("stdout = %q, want %q", got, want)
		}
	})

	t.Run("partial_off_preserves_others_json", func(t *testing.T) {
		t.Parallel()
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

	t.Run("disable_single_stage_with_zero_and_off", func(t *testing.T) {
		t.Parallel()
		fs := &fakeSession{state: domain.SessionState{
			Backend:    "fake-session",
			Enabled:    true,
			StandbySec: 300,
			SuspendSec: 600,
			OffSec:     900,
		}}
		env, stdout, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SetArgs([]string{"idle", "set", "--suspend", "0"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "screen-sleep: on (standby 5m, off 15m)\nscreensaver: off"
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Fatalf("stdout = %q, want %q", got, want)
		}

		stdout.Reset()
		cmd = session.New(env)
		cmd.SetArgs([]string{"idle", "set", "--standby", "off"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want = "screen-sleep: on (off 15m)\nscreensaver: off"
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Fatalf("stdout = %q, want %q", got, want)
		}
	})

	t.Run("out_of_order_rejected", func(t *testing.T) {
		t.Parallel()
		fs := &fakeSession{state: domain.SessionState{Backend: "fake-session"}}
		env, _, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"idle", "set", "--standby", "10m", "--suspend", "5m"})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("expected error for out-of-order timeouts")
		}
	})

	t.Run("out_of_order_against_existing_rejected", func(t *testing.T) {
		t.Parallel()
		fs := &fakeSession{state: domain.SessionState{
			Backend:    "fake-session",
			Enabled:    true,
			StandbySec: 300,
			SuspendSec: 600,
			OffSec:     900,
		}}
		env, _, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"idle", "set", "--off", "5m"})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("expected error when --off is less than existing --suspend")
		}
	})
}

func TestIdleSetErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		args       []string
		wantPrefix string
	}{
		{
			name:       "no_args_no_flags",
			args:       []string{"idle", "set"},
			wantPrefix: "requires at least ",
		},
		{
			name:       "positional_and_standby",
			args:       []string{"idle", "set", "10m", "--standby", "5m"},
			wantPrefix: "invalid argument",
		},
		{
			name:       "positional_and_off",
			args:       []string{"idle", "set", "10m", "--off", "15m"},
			wantPrefix: "invalid argument",
		},
		{
			name:       "empty_duration",
			args:       []string{"idle", "set", ""},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "whitespace_duration",
			args:       []string{"idle", "set", "   "},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "negative_integer_via_flag",
			args:       []string{"idle", "set", "--off", "-10"},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "negative_duration_via_flag",
			args:       []string{"idle", "set", "--standby", "-5m"},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "negative_duration_positional",
			args:       []string{"idle", "set", "--", "-5m"},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "subsecond_duration",
			args:       []string{"idle", "set", "1500ms"},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "invalid_string",
			args:       []string{"idle", "set", "soon"},
			wantPrefix: "invalid argument ",
		},
		{
			name:       "invalid_flag_duration",
			args:       []string{"idle", "set", "--suspend", "1.5s"},
			wantPrefix: "invalid argument ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := &fakeSession{state: domain.SessionState{Backend: "fake-session"}}
			env, _, _ := newSessionEnv(fs, false)
			cmd := session.New(env)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for args %v, got nil", tc.args)
			}
			if !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Fatalf("error = %q, want prefix %q", err.Error(), tc.wantPrefix)
			}
		})
	}
}

func TestScreenSaverCommands(t *testing.T) {
	t.Parallel()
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
			name:     "get_on_with_timeout",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			action:   "get",
			wantOn:   true,
			wantText: "screensaver: on (after 10m)",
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
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false, ScreenSaverSec: 300},
			action:   "on",
			wantMode: "on",
			wantOn:   true,
			wantText: "screensaver: on (after 5m)",
		},
		{
			name:     "off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 300},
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
				t.Parallel()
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
				if got.ScreenSaver != tc.wantOn || got.Backend != tc.initial.Backend || got.ScreenSaverSec != tc.initial.ScreenSaverSec {
					t.Fatalf("got state = %+v, want screensaver=%v backend=%s sec=%d", got, tc.wantOn, tc.initial.Backend, tc.initial.ScreenSaverSec)
				}
			})
		}
	}
}

func TestScreenSaverSet(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		initial  domain.SessionState
		arg      string
		wantOn   bool
		wantSec  int
		wantText string
		wantErr  bool
	}{
		{
			name:     "set_10m",
			initial:  domain.SessionState{Backend: "fake-session"},
			arg:      "10m",
			wantOn:   true,
			wantSec:  600,
			wantText: "screensaver: on (after 10m)",
		},
		{
			name:     "set_90s",
			initial:  domain.SessionState{Backend: "fake-session"},
			arg:      "90",
			wantOn:   true,
			wantSec:  90,
			wantText: "screensaver: on (after 1m30s)",
		},
		{
			name:     "set_0",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:      "0",
			wantOn:   false,
			wantSec:  0,
			wantText: "screensaver: off",
		},
		{
			name:     "set_off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:      "off",
			wantOn:   false,
			wantSec:  0,
			wantText: "screensaver: off",
		},
		{
			name:     "set_never",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:      "never",
			wantOn:   false,
			wantSec:  0,
			wantText: "screensaver: off",
		},
		{
			name:    "set_invalid",
			initial: domain.SessionState{Backend: "fake-session"},
			arg:     "soon",
			wantErr: true,
		},
		{
			name:    "set_subsecond",
			initial: domain.SessionState{Backend: "fake-session"},
			arg:     "500ms",
			wantErr: true,
		},
		{
			name:    "set_empty",
			initial: domain.SessionState{Backend: "fake-session"},
			arg:     "",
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
				t.Parallel()
				fs := &fakeSession{state: tc.initial}
				env, stdout, _ := newSessionEnv(fs, jsonOut)

				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"screensaver", "set", tc.arg})
				err := cmd.Execute()
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got nil")
					}
					if !strings.HasPrefix(err.Error(), "invalid argument ") {
						t.Fatalf("error = %q, want prefix %q", err.Error(), "invalid argument ")
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if fs.lastScreenSaverTimeout == nil || *fs.lastScreenSaverTimeout != tc.wantSec {
					t.Fatalf("SetScreenSaverTimeout = %v, want %d", fs.lastScreenSaverTimeout, tc.wantSec)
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
				if got.ScreenSaver != tc.wantOn || got.ScreenSaverSec != tc.wantSec {
					t.Fatalf("got state = %+v, want screensaver=%v sec=%d", got, tc.wantOn, tc.wantSec)
				}
			})
		}
	}
}
