package audio_test

import (
	"bytes"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/audio"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type basicAudio struct {
	status domain.AudioStatus
}

func (b basicAudio) Status() (domain.AudioStatus, error) { return b.status, nil }
func (b basicAudio) SetVolume(string) (int, error)       { return b.status.Volume, nil }
func (b basicAudio) SetMute(string) (bool, error)        { return b.status.Muted, nil }
func (b basicAudio) ListSinks() ([]domain.AudioDevice, error) {
	return nil, nil
}

func newTestEnv(b domain.Audio, name string) (*cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Audio]("audio")
	reg.Register(registry.Factory[domain.Audio]{
		Name:     name,
		Priority: 10,
		New:      func() (domain.Audio, error) { return b, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Audio:     reg,
	}
	return env, &stdout, &stderr
}

func TestAudioSwitcherErrorDoesNotHardcodeBackends(t *testing.T) {
	env, _, _ := newTestEnv(basicAudio{}, "fake-basic")
	cmd := audio.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	for _, args := range [][]string{
		{"input", "list"},
		{"input", "get"},
		{"input", "set", "mic"},
		{"output", "set", "speakers"},
	} {
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("args %v: expected error for non-switcher backend", args)
		}
		msg := err.Error()
		if !strings.Contains(msg, `audio backend "fake-basic" does not support switching devices or listing inputs`) {
			t.Fatalf("args %v: unexpected error message %q", args, msg)
		}
		if strings.Contains(msg, "wpctl") || strings.Contains(msg, "pactl") {
			t.Fatalf("args %v: error message leaked backend names: %q", args, msg)
		}
	}
}

func TestAudioStatusJSONSuppressesWarnings(t *testing.T) {
	env, stdout, stderr := newTestEnv(basicAudio{
		status: domain.AudioStatus{
			Backend:  "fake-basic",
			Volume:   55,
			Warnings: []string{"test warning"},
		},
	}, "fake-basic")
	env.JSONOutput = true

	cmd := audio.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"status"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("status error: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected no stderr warnings in JSON mode, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), `"volume": 55`) {
		t.Fatalf("unexpected stdout JSON: %q", stdout.String())
	}
}
