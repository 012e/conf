package session_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/session"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

var update = flag.Bool("update", false, "update golden files")

type fakeSession struct {
	state domain.SessionState

	lastScreenSaverMode    string
	lastScreenSaverTimeout *int
}

func (f *fakeSession) Status() (domain.SessionState, error) {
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
		return f.state, errors.New("invalid argument: negative timeout")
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

func runSessionJSON(t *testing.T, fs *fakeSession, args ...string) domain.SessionState {
	t.Helper()
	env, stdout, _ := newSessionEnv(fs, true)
	cmd := session.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error for args %v: %v", args, err)
	}
	var got domain.SessionState
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid json %q: %v", stdout.String(), err)
	}
	return got
}

func TestSubcommandOrderAndShort(t *testing.T) {
	t.Parallel()
	fs := &fakeSession{}
	env, _, _ := newSessionEnv(fs, false)
	cmd := session.New(env)

	if want := "Manage screen-off, sleep, and screensaver timeouts"; cmd.Short != want {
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

func TestScreenSaverCommands(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		initial  domain.SessionState
		action   string
		wantMode string
		wantOn   bool
	}{
		{
			name:    "get_on",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			action:  "get",
			wantOn:  true,
		},
		{
			name:    "get_on_with_timeout",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			action:  "get",
			wantOn:  true,
		},
		{
			name:    "get_off",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			action:  "get",
			wantOn:  false,
		},
		{
			name:     "on",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false, ScreenSaverSec: 300},
			action:   "on",
			wantMode: "on",
			wantOn:   true,
		},
		{
			name:     "off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 300},
			action:   "off",
			wantMode: "off",
			wantOn:   false,
		},
		{
			name:     "toggle_on_to_off",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   false,
		},
		{
			name:     "toggle_off_to_on",
			initial:  domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			action:   "toggle",
			wantMode: "toggle",
			wantOn:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := &fakeSession{state: tc.initial}
			got := runSessionJSON(t, fs, "screensaver", tc.action)
			if fs.lastScreenSaverMode != tc.wantMode {
				t.Fatalf("SetScreenSaver mode = %q, want %q", fs.lastScreenSaverMode, tc.wantMode)
			}
			if got.ScreenSaver != tc.wantOn || got.Backend != tc.initial.Backend || got.ScreenSaverSec != tc.initial.ScreenSaverSec {
				t.Fatalf("got state = %+v, want screensaver=%v backend=%s sec=%d", got, tc.wantOn, tc.initial.Backend, tc.initial.ScreenSaverSec)
			}
		})
	}
}

func TestScreenSaverSet(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		initial domain.SessionState
		arg     string
		wantOn  bool
		wantSec int
		wantErr bool
	}{
		{
			name:    "set_10m",
			initial: domain.SessionState{Backend: "fake-session"},
			arg:     "10m",
			wantOn:  true,
			wantSec: 600,
		},
		{
			name:    "set_90s",
			initial: domain.SessionState{Backend: "fake-session"},
			arg:     "90",
			wantOn:  true,
			wantSec: 90,
		},
		{
			name:    "set_0",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:     "0",
			wantOn:  false,
			wantSec: 0,
		},
		{
			name:    "set_off",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:     "off",
			wantOn:  false,
			wantSec: 0,
		},
		{
			name:    "set_never",
			initial: domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 600},
			arg:     "never",
			wantOn:  false,
			wantSec: 0,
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
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := &fakeSession{state: tc.initial}
			if tc.wantErr {
				env, _, _ := newSessionEnv(fs, false)
				cmd := session.New(env)
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"screensaver", "set", tc.arg})
				err := cmd.Execute()
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.HasPrefix(err.Error(), "invalid argument ") {
					t.Fatalf("error = %q, want prefix %q", err.Error(), "invalid argument ")
				}
				return
			}
			got := runSessionJSON(t, fs, "screensaver", "set", tc.arg)
			if fs.lastScreenSaverTimeout == nil || *fs.lastScreenSaverTimeout != tc.wantSec {
				t.Fatalf("SetScreenSaverTimeout = %v, want %d", fs.lastScreenSaverTimeout, tc.wantSec)
			}
			if got.ScreenSaver != tc.wantOn || got.ScreenSaverSec != tc.wantSec {
				t.Fatalf("got state = %+v, want screensaver=%v sec=%d", got, tc.wantOn, tc.wantSec)
			}
		})
	}
}

func TestSessionHumanTextFormatting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		state domain.SessionState
		args  []string
	}{
		{
			name:  "screensaver_only_off",
			state: domain.SessionState{Backend: "fake-session", ScreenSaver: false},
			args:  []string{"screensaver", "get"},
		},
		{
			name:  "screensaver_only_on",
			state: domain.SessionState{Backend: "fake-session", ScreenSaver: true},
			args:  []string{"screensaver", "get"},
		},
		{
			name:  "screensaver_only_on_timeout",
			state: domain.SessionState{Backend: "fake-session", ScreenSaver: true, ScreenSaverSec: 90},
			args:  []string{"screensaver", "get"},
		},
	}

	var buf strings.Builder
	for i, tc := range cases {
		fs := &fakeSession{state: tc.state}
		env, stdout, _ := newSessionEnv(fs, false)
		cmd := session.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if i > 0 {
			buf.WriteByte('\n')
		}
		buf.WriteString("=== ")
		buf.WriteString(tc.name)
		buf.WriteString(" ===\n")
		buf.WriteString(stdout.String())
	}

	goldenPath := filepath.Join("testdata", "session_text.golden")
	got := buf.String()
	if *update {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("mkdir testdata: %v", err)
		}
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden file: %v", err)
		}
		return
	}

	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %s: %v", goldenPath, err)
	}
	if want := string(wantBytes); got != want {
		t.Fatalf("human text output mismatch (run with -update to refresh %s):\ngot:\n%s\nwant:\n%s", goldenPath, got, want)
	}
}
