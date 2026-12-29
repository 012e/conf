package notify_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/notify"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeNotify struct {
	paused   bool
	lastMode string
	cleared  bool
}

func (f *fakeNotify) Status() (domain.NotifyStatus, error) {
	return domain.NotifyStatus{Backend: "fake", Paused: f.paused}, nil
}
func (f *fakeNotify) SetPaused(mode string) (bool, error) {
	f.lastMode = mode
	switch mode {
	case "on":
		f.paused = true
	case "off":
		f.paused = false
	case "toggle":
		f.paused = !f.paused
	}
	return f.paused, nil
}
func (f *fakeNotify) CloseAll() error {
	f.cleared = true
	return nil
}

func newNotifyEnv(fn *fakeNotify, jsonOut bool) (*cli.Env, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Notify]("notify")
	reg.Register(registry.Factory[domain.Notify]{
		Name: "fake",
		New:  func() (domain.Notify, error) { return fn, nil },
	})
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Notify:     reg,
	}, &stdout
}

func TestNotifyZeroArgCommandsRejectArgs(t *testing.T) {
	t.Parallel()
	env, _ := newNotifyEnv(&fakeNotify{}, false)
	cmd := notify.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	for _, args := range [][]string{
		{"get", "extra"},
		{"pause", "extra"},
		{"resume", "extra"},
		{"toggle", "extra"},
		{"clear", "extra"},
	} {
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Fatalf("expected notify %v to reject positional args", args)
		}
	}
}

func TestNotifyCommandsJSONAndText(t *testing.T) {
	t.Parallel()
	fn := &fakeNotify{}

	for _, tc := range []struct {
		arg      string
		wantText string
		wantJSON map[string]bool
	}{
		{"get", "active", map[string]bool{"paused": false}},
		{"pause", "paused", map[string]bool{"paused": true}},
		{"toggle", "active", map[string]bool{"paused": false}},
		{"pause", "paused", map[string]bool{"paused": true}},
		{"resume", "active", map[string]bool{"paused": false}},
		{"clear", "cleared all notifications", map[string]bool{"cleared": true}},
	} {
		env, stdout := newNotifyEnv(fn, false)
		cmd := notify.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{tc.arg})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("notify %s (text) failed: %v", tc.arg, err)
		}
		if got := strings.TrimSpace(stdout.String()); got != tc.wantText {
			t.Errorf("notify %s text = %q, want %q", tc.arg, got, tc.wantText)
		}
	}

	fn = &fakeNotify{}
	for _, tc := range []struct {
		arg      string
		wantKey  string
		wantBool bool
	}{
		{"get", "paused", false},
		{"pause", "paused", true},
		{"resume", "paused", false},
		{"toggle", "paused", true},
		{"clear", "cleared", true},
	} {
		env, stdout := newNotifyEnv(fn, true)
		cmd := notify.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{tc.arg})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("notify %s (json) failed: %v", tc.arg, err)
		}
		var got map[string]bool
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("notify %s invalid json %q: %v", tc.arg, stdout.String(), err)
		}
		if val, ok := got[tc.wantKey]; !ok || val != tc.wantBool {
			t.Errorf("notify %s json = %v, want %s=%v", tc.arg, got, tc.wantKey, tc.wantBool)
		}
	}
	if !fn.cleared {
		t.Error("expected CloseAll to be called by notify clear")
	}
}
