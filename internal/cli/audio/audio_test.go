package audio_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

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

type recordingAudio struct {
	volume  int
	lastSet string
	sinks   []domain.AudioDevice
	sources []domain.AudioDevice
}

func (r *recordingAudio) Status() (domain.AudioStatus, error) {
	return domain.AudioStatus{Volume: r.volume}, nil
}

func (r *recordingAudio) SetVolume(spec string) (int, error) {
	r.lastSet = spec
	return r.volume, nil
}

func (r *recordingAudio) SetMute(string) (bool, error) { return false, nil }

func (r *recordingAudio) ListSinks() ([]domain.AudioDevice, error) { return r.sinks, nil }

func (r *recordingAudio) ListSources() ([]domain.AudioDevice, error) { return r.sources, nil }

func (r *recordingAudio) SetDefaultSink(string) (domain.AudioDevice, error) {
	return domain.AudioDevice{}, nil
}

func (r *recordingAudio) SetDefaultSource(string) (domain.AudioDevice, error) {
	return domain.AudioDevice{}, nil
}

func newTestRoot(b domain.Audio, name string) (*cobra.Command, *bytes.Buffer) {
	env, stdout, _ := newTestEnv(b, name)
	root := &cobra.Command{Use: "conf", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&env.JSONOutput, "json", false, "Emit JSON")
	root.AddCommand(audio.New(env))
	return root, stdout
}

func TestAudioVolumeSetAllowsNegativeArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantSpec string
		wantJSON bool
	}{
		{name: "negative percent", args: []string{"audio", "volume", "set", "-5%"}, wantSpec: "-5%"},
		{name: "negative integer", args: []string{"audio", "volume", "set", "-10"}, wantSpec: "-10"},
		{name: "negative decimal", args: []string{"audio", "volume", "set", "-0.5"}, wantSpec: "-0.5"},
		{name: "negative percent with json after", args: []string{"audio", "volume", "set", "-5%", "--json"}, wantSpec: "-5%", wantJSON: true},
		{name: "negative percent with json before", args: []string{"--json", "audio", "volume", "set", "-5%"}, wantSpec: "-5%", wantJSON: true},
		{name: "negative percent with backend after", args: []string{"audio", "volume", "set", "-5%", "--backend", "fake-rec"}, wantSpec: "-5%"},
		{name: "negative percent with backend before", args: []string{"audio", "volume", "set", "--backend", "fake-rec", "-5%"}, wantSpec: "-5%"},
		{name: "negative percent with double dash", args: []string{"audio", "volume", "set", "--", "-5%"}, wantSpec: "-5%"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recordingAudio{volume: 42}
			root, stdout := newTestRoot(rec, "fake-rec")
			root.SetArgs(tc.args)
			if err := root.Execute(); err != nil {
				t.Fatalf("args %v unexpected error: %v", tc.args, err)
			}
			if rec.lastSet != tc.wantSpec {
				t.Fatalf("args %v passed %q to SetVolume, want %q", tc.args, rec.lastSet, tc.wantSpec)
			}
			if tc.wantJSON {
				var got map[string]int
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
					t.Fatalf("args %v invalid JSON %q: %v", tc.args, stdout.String(), err)
				}
				if got["volume"] != 42 {
					t.Fatalf("args %v JSON volume = %d, want 42", tc.args, got["volume"])
				}
			} else if strings.TrimSpace(stdout.String()) != "42%" {
				t.Fatalf("args %v stdout = %q, want %q", tc.args, stdout.String(), "42%\n")
			}
		})
	}
}

func TestAudioListJSONReturnsEmptyArrayWhenNil(t *testing.T) {
	for _, args := range [][]string{
		{"audio", "output", "list", "--json"},
		{"audio", "input", "list", "--json"},
	} {
		rec := &recordingAudio{sinks: nil, sources: nil}
		root, stdout := newTestRoot(rec, "fake-rec")
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("args %v unexpected error: %v", args, err)
		}
		if got := strings.TrimSpace(stdout.String()); got != "[]" {
			t.Fatalf("args %v JSON output = %q, want %q", args, got, "[]")
		}
	}
}
