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
func (b basicAudio) SetVolume(int) (int, error)         { return b.status.Volume, nil }
func (b basicAudio) AdjustVolume(int) (int, error)      { return b.status.Volume, nil }
func (b basicAudio) SetMute(string) (bool, error)       { return b.status.Muted, nil }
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
	t.Parallel()
	env, _, _ := newTestEnv(basicAudio{}, "fake-basic")
	cmd := audio.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	for _, args := range [][]string{
		{"mic", "list"},
		{"mic", "get"},
		{"mic", "set", "mic"},
		{"speaker", "set", "speakers"},
	} {
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("args %v: expected error for non-switcher backend", args)
		}
		msg := err.Error()
		if !strings.Contains(msg, `audio backend "fake-basic" does not support switching devices or listing microphones`) {
			t.Fatalf("args %v: unexpected error message %q", args, msg)
		}
		if strings.Contains(msg, "wpctl") || strings.Contains(msg, "pactl") {
			t.Fatalf("args %v: error message leaked backend names: %q", args, msg)
		}
	}
}

type recordingAudio struct {
	volume       int
	lastSet      int
	setCalled    bool
	lastDelta    int
	adjustCalled bool
	sinks        []domain.AudioDevice
	sources      []domain.AudioDevice
}

func (r *recordingAudio) Status() (domain.AudioStatus, error) {
	return domain.AudioStatus{Volume: r.volume}, nil
}

func (r *recordingAudio) SetVolume(percent int) (int, error) {
	r.setCalled = true
	r.lastSet = percent
	return r.volume, nil
}

func (r *recordingAudio) AdjustVolume(delta int) (int, error) {
	r.adjustCalled = true
	r.lastDelta = delta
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

func TestAudioVolumeSetUpDown(t *testing.T) {
	t.Parallel()
	t.Run("set absolute values", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			args     []string
			wantPct  int
			wantJSON bool
		}{
			{name: "percent", args: []string{"audio", "volume", "set", "50%"}, wantPct: 50},
			{name: "integer", args: []string{"audio", "volume", "set", "60"}, wantPct: 60},
			{name: "ratio", args: []string{"audio", "volume", "set", "0.5"}, wantPct: 50},
			{name: "json", args: []string{"--json", "audio", "volume", "set", "50%"}, wantPct: 50, wantJSON: true},
			{name: "backend", args: []string{"audio", "volume", "set", "50%", "--backend", "fake-rec"}, wantPct: 50},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rec := &recordingAudio{volume: 42}
				root, stdout := newTestRoot(rec, "fake-rec")
				root.SetArgs(tc.args)
				if err := root.Execute(); err != nil {
					t.Fatalf("args %v unexpected error: %v", tc.args, err)
				}
				if !rec.setCalled || rec.lastSet != tc.wantPct {
					t.Fatalf("args %v SetVolume called=%v pct=%d, want true/%d", tc.args, rec.setCalled, rec.lastSet, tc.wantPct)
				}
				if rec.adjustCalled {
					t.Fatalf("args %v unexpectedly called AdjustVolume", tc.args)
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
	})

	t.Run("up and down", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			args      []string
			wantDelta int
			wantJSON  bool
		}{
			{name: "up percent", args: []string{"audio", "volume", "up", "5%"}, wantDelta: 5},
			{name: "up integer", args: []string{"audio", "volume", "up", "10"}, wantDelta: 10},
			{name: "up json", args: []string{"--json", "audio", "volume", "up", "5%"}, wantDelta: 5, wantJSON: true},
			{name: "up backend", args: []string{"audio", "volume", "up", "5%", "--backend", "fake-rec"}, wantDelta: 5},
			{name: "down percent", args: []string{"audio", "volume", "down", "5%"}, wantDelta: -5},
			{name: "down integer", args: []string{"audio", "volume", "down", "15"}, wantDelta: -15},
			{name: "down json", args: []string{"--json", "audio", "volume", "down", "5%"}, wantDelta: -5, wantJSON: true},
			{name: "down backend", args: []string{"audio", "volume", "down", "5%", "--backend", "fake-rec"}, wantDelta: -5},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rec := &recordingAudio{volume: 42}
				root, stdout := newTestRoot(rec, "fake-rec")
				root.SetArgs(tc.args)
				if err := root.Execute(); err != nil {
					t.Fatalf("args %v unexpected error: %v", tc.args, err)
				}
				if !rec.adjustCalled || rec.lastDelta != tc.wantDelta {
					t.Fatalf("args %v AdjustVolume called=%v delta=%d, want true/%d", tc.args, rec.adjustCalled, rec.lastDelta, tc.wantDelta)
				}
				if rec.setCalled {
					t.Fatalf("args %v unexpectedly called SetVolume", tc.args)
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
	})

	t.Run("rejections do not invoke backend", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			args      []string
			errSubstr string
		}{
			{name: "set +5%", args: []string{"audio", "volume", "set", "+5%"}, errSubstr: "relative adjustments are not supported"},
			{name: "set -5%", args: []string{"audio", "volume", "set", "-5%"}, errSubstr: "unknown shorthand flag"},
			{name: "set -- -5%", args: []string{"audio", "volume", "set", "--", "-5%"}, errSubstr: "relative adjustments are not supported"},
			{name: "up +5%", args: []string{"audio", "volume", "up", "+5%"}, errSubstr: "unsigned percentage"},
			{name: "down +5%", args: []string{"audio", "volume", "down", "+5%"}, errSubstr: "unsigned percentage"},
			{name: "up 0", args: []string{"audio", "volume", "up", "0"}, errSubstr: "greater than 0"},
			{name: "down 0%", args: []string{"audio", "volume", "down", "0%"}, errSubstr: "greater than 0"},
			{name: "up -5%", args: []string{"audio", "volume", "up", "-5%"}, errSubstr: "unknown shorthand flag"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rec := &recordingAudio{volume: 42}
				root, _ := newTestRoot(rec, "fake-rec")
				root.SetArgs(tc.args)
				err := root.Execute()
				if err == nil {
					t.Fatalf("args %v expected error, got nil", tc.args)
				}
				if !strings.Contains(err.Error(), tc.errSubstr) {
					t.Fatalf("args %v error = %q, want substring %q", tc.args, err.Error(), tc.errSubstr)
				}
				if rec.setCalled || rec.adjustCalled {
					t.Fatalf("args %v should not invoke backend (set=%v, adjust=%v)", tc.args, rec.setCalled, rec.adjustCalled)
				}
			})
		}
	})
}

func TestAudioListJSONReturnsEmptyArrayWhenNil(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"audio", "speaker", "list", "--json"},
		{"audio", "mic", "list", "--json"},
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
