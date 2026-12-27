package notify_test

import (
	"bytes"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/notify"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeNotify struct{}

func (fakeNotify) Status() (domain.NotifyStatus, error) {
	return domain.NotifyStatus{Backend: "fake"}, nil
}
func (fakeNotify) SetPaused(string) (bool, error) { return true, nil }
func (fakeNotify) CloseAll() error                { return nil }

func TestNotifyZeroArgCommandsRejectArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Notify]("notify")
	reg.Register(registry.Factory[domain.Notify]{
		Name: "fake",
		New:  func() (domain.Notify, error) { return fakeNotify{}, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Notify:    reg,
	}

	cmd := notify.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	for _, sub := range []string{"status", "close"} {
		cmd.SetArgs([]string{sub, "extra"})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("expected notify %s to reject positional args", sub)
		}
	}
}
