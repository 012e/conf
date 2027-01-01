package audio_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/audio"
	"conf/internal/domain"
)

type fakeRunner struct {
	calls []string
	run   func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(append([]string{name}, args...), " "))
	return f.run(name, args...)
}

func TestParseWpctlStatusAndVolume(t *testing.T) {
	t.Parallel()
	sample := `PipeWire 'pipewire-0' [1.6.2]
Audio
 ├─ Sinks:
 │      44. HDMI / DisplayPort 1 Output [vol: 1.00]
 │  *   58. Speaker [vol: 0.60]
 │      65. Blackwire C3220 Headset [vol: 0.57 MUTED]
 │
 ├─ Sources:
 │  *   60. Digital Microphone [vol: 0.46]
 │
Video
 ├─ Sinks:
 │      99. Should Be Ignored [vol: 1.00]
`
	sinks := audio.ParseWpctlStatus(sample, "Sinks")
	if len(sinks) != 3 {
		t.Fatalf("expected 3 sinks, got %d: %+v", len(sinks), sinks)
	}
	if !sinks[1].Default || sinks[1].ID != "58" || sinks[1].Volume != 60 {
		t.Fatalf("unexpected default sink: %+v", sinks[1])
	}
	if !sinks[2].Muted || sinks[2].Description != "Blackwire C3220 Headset" {
		t.Fatalf("unexpected muted sink: %+v", sinks[2])
	}

	vol, muted, err := audio.ParseWpctlVolume("Volume: 0.57 [MUTED]")
	if err != nil || vol != 57 || !muted {
		t.Fatalf("unexpected ParseWpctlVolume result: vol=%d muted=%v err=%v", vol, muted, err)
	}
}

func TestMatchDevice(t *testing.T) {
	t.Parallel()
	devs := []domain.AudioDevice{
		{ID: "58", Name: "alsa_output.speaker", Description: "Built-in Speaker"},
		{ID: "65", Name: "alsa_output.usb-Plantronics", Description: "Blackwire C3220 Headset"},
	}
	d, err := audio.MatchDevice(devs, "blackwire")
	if err != nil || d.ID != "65" {
		t.Fatalf("expected headset match, got %+v err=%v", d, err)
	}
	if _, err := audio.MatchDevice(devs, "missing"); err == nil {
		t.Fatalf("expected error on missing device")
	}
}

func TestAmixerDoesNotImplementAudioSwitcher(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{run: func(_ string, _ ...string) (string, error) {
		return "", nil
	}}
	b, err := audio.AmixerFactory(r).New()
	if err != nil {
		t.Fatalf("AmixerFactory.New() error: %v", err)
	}
	if _, ok := b.(domain.AudioSwitcher); ok {
		t.Fatalf("amixerBackend must not implement domain.AudioSwitcher")
	}
}

func TestWpctlImplementsAudioSwitcherAndSetVolumeLimit(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 120%":
			return "", nil
		case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
			return "Volume: 1.20\n", nil
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}
	b, err := audio.WpctlFactory(r).New()
	if err != nil {
		t.Fatalf("WpctlFactory.New() error: %v", err)
	}
	if _, ok := b.(domain.AudioSwitcher); !ok {
		t.Fatalf("wpctlBackend must implement domain.AudioSwitcher")
	}
	vol, err := b.SetVolume(120)
	if err != nil {
		t.Fatalf("SetVolume(120) error: %v", err)
	}
	if vol != 120 {
		t.Fatalf("SetVolume(120) = %d, want 120", vol)
	}
	if len(r.calls) == 0 || r.calls[0] != "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 120%" {
		t.Fatalf("expected wpctl set-volume -l 1.5, got calls: %v", r.calls)
	}
}

func TestAudioBackendsSetAndAdjustVolume(t *testing.T) {
	t.Parallel()
	t.Run("wpctl", func(t *testing.T) {
		t.Parallel()
		volState := "Volume: 0.50\n"
		r := &fakeRunner{run: func(name string, args ...string) (string, error) {
			cmd := strings.Join(append([]string{name}, args...), " ")
			switch cmd {
			case "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 5%+":
				volState = "Volume: 0.55\n"
				return "", nil
			case "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 10%-":
				volState = "Volume: 0.45\n"
				return "", nil
			case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
				return volState, nil
			default:
				t.Errorf("unexpected command: %q", cmd)
				return "", errors.New("unexpected command")
			}
		}}
		b, err := audio.WpctlFactory(r).New()
		if err != nil {
			t.Fatalf("WpctlFactory.New() error: %v", err)
		}
		if _, err := b.SetVolume(-1); err == nil {
			t.Fatalf("SetVolume(-1) expected error")
		}
		if _, err := b.SetVolume(151); err == nil {
			t.Fatalf("SetVolume(151) expected error")
		}
		if vol, err := b.AdjustVolume(5); err != nil || vol != 55 {
			t.Fatalf("AdjustVolume(5) = (%d, %v), want (55, nil)", vol, err)
		}
		if vol, err := b.AdjustVolume(-10); err != nil || vol != 45 {
			t.Fatalf("AdjustVolume(-10) = (%d, %v), want (45, nil)", vol, err)
		}
	})

	t.Run("pactl", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{run: func(name string, args ...string) (string, error) {
			cmd := strings.Join(append([]string{name}, args...), " ")
			switch cmd {
			case "pactl set-sink-volume @DEFAULT_SINK@ 50%",
				"pactl set-sink-volume @DEFAULT_SINK@ +5%",
				"pactl set-sink-volume @DEFAULT_SINK@ -15%":
				return "", nil
			case "pactl get-default-sink":
				return "alsa_output.speaker\n", nil
			case "pactl --format=json list sinks":
				return `[{"index":1,"name":"alsa_output.speaker","description":"Speaker","mute":false,"volume":{"front-left":{"value_percent":"50%"}}}]`, nil
			case "pactl get-default-source":
				return "", nil
			case "pactl --format=json list sources":
				return `[]`, nil
			default:
				t.Errorf("unexpected command: %q", cmd)
				return "", errors.New("unexpected command")
			}
		}}
		b, err := audio.PactlFactory(r).New()
		if err != nil {
			t.Fatalf("PactlFactory.New() error: %v", err)
		}
		if _, err := b.SetVolume(-1); err == nil {
			t.Fatalf("SetVolume(-1) expected error")
		}
		if _, err := b.SetVolume(151); err == nil {
			t.Fatalf("SetVolume(151) expected error")
		}
		if vol, err := b.SetVolume(50); err != nil || vol != 50 {
			t.Fatalf("SetVolume(50) = (%d, %v), want (50, nil)", vol, err)
		}
		if vol, err := b.AdjustVolume(5); err != nil || vol != 50 {
			t.Fatalf("AdjustVolume(5) = (%d, %v), want (50, nil)", vol, err)
		}
		if vol, err := b.AdjustVolume(-15); err != nil || vol != 50 {
			t.Fatalf("AdjustVolume(-15) = (%d, %v), want (50, nil)", vol, err)
		}
	})

	t.Run("amixer", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{run: func(name string, args ...string) (string, error) {
			cmd := strings.Join(append([]string{name}, args...), " ")
			switch cmd {
			case "amixer sset Master 65%":
				return "Mono: Playback 44 [65%] [on]\n", nil
			case "amixer sset Master 5%+":
				return "Mono: Playback 48 [70%] [on]\n", nil
			case "amixer sset Master 10%-":
				return "Mono: Playback 40 [60%] [on]\n", nil
			default:
				t.Errorf("unexpected command: %q", cmd)
				return "", errors.New("unexpected command")
			}
		}}
		b, err := audio.AmixerFactory(r).New()
		if err != nil {
			t.Fatalf("AmixerFactory.New() error: %v", err)
		}
		if _, err := b.SetVolume(-1); err == nil {
			t.Fatalf("SetVolume(-1) expected error")
		}
		if _, err := b.SetVolume(151); err == nil {
			t.Fatalf("SetVolume(151) expected error")
		}
		if vol, err := b.SetVolume(65); err != nil || vol != 65 {
			t.Fatalf("SetVolume(65) = (%d, %v), want (65, nil)", vol, err)
		}
		if vol, err := b.AdjustVolume(5); err != nil || vol != 70 {
			t.Fatalf("AdjustVolume(5) = (%d, %v), want (70, nil)", vol, err)
		}
		if vol, err := b.AdjustVolume(-10); err != nil || vol != 60 {
			t.Fatalf("AdjustVolume(-10) = (%d, %v), want (60, nil)", vol, err)
		}
	})
}

func TestWpctlStatusSingleCallAndEnrichDefaultsOnly(t *testing.T) {
	t.Parallel()
	sample := `PipeWire 'pipewire-0' [1.6.2]
Audio
 ├─ Sinks:
 │      44. HDMI / DisplayPort 1 Output [vol: 1.00]
 │  *   58. Speaker [vol: 0.60]
 │      65. Blackwire C3220 Headset [vol: 0.57 MUTED]
 │
 ├─ Sources:
 │      59. Headset Mic [vol: 0.80]
 │  *   60. Digital Microphone [vol: 0.46]
 │
Video
`
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
			return "Volume: 0.65 [MUTED]\n", nil
		case "wpctl status":
			return sample, nil
		case "wpctl inspect 58":
			return "id 58, type PipeWire:Interface:Node\n * node.name = \"alsa_output.speaker\"\n * node.description = \"Built-in Speaker\"\n", nil
		case "wpctl inspect 60":
			return "id 60, type PipeWire:Interface:Node\n * node.name = \"alsa_input.mic\"\n * node.description = \"Built-in Mic\"\n", nil
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}
	b, err := audio.WpctlFactory(r).New()
	if err != nil {
		t.Fatalf("WpctlFactory.New() error: %v", err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if len(st.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", st.Warnings)
	}
	if st.Volume != 65 || !st.Muted {
		t.Fatalf("unexpected volume/muted: %+v", st)
	}
	if st.Sink == nil || st.Sink.ID != "58" || st.Sink.Name != "alsa_output.speaker" || st.Sink.Description != "Built-in Speaker" || st.Sink.Volume != 65 || !st.Sink.Muted {
		t.Fatalf("unexpected sink: %+v", st.Sink)
	}
	if st.Source == nil || st.Source.ID != "60" || st.Source.Name != "alsa_input.mic" || st.Source.Description != "Built-in Mic" {
		t.Fatalf("unexpected source: %+v", st.Source)
	}

	statusCalls := 0
	inspectCalls := []string{}
	for _, c := range r.calls {
		if c == "wpctl status" {
			statusCalls++
		}
		if strings.HasPrefix(c, "wpctl inspect ") {
			inspectCalls = append(inspectCalls, c)
		}
	}
	if statusCalls != 1 {
		t.Fatalf("expected 1 wpctl status call, got %d (calls: %v)", statusCalls, r.calls)
	}
	if len(inspectCalls) != 2 || inspectCalls[0] != "wpctl inspect 58" || inspectCalls[1] != "wpctl inspect 60" {
		t.Fatalf("expected wpctl inspect only for default sink/source (58, 60), got %v", inspectCalls)
	}
}

func TestWpctlStatusRecordsWarningOnStatusFailure(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
			return "Volume: 0.50\n", nil
		case "wpctl status":
			return "", errors.New("status unavailable")
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}
	b, err := audio.WpctlFactory(r).New()
	if err != nil {
		t.Fatalf("WpctlFactory.New() error: %v", err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status() unexpected error: %v", err)
	}
	if st.Volume != 50 || st.Muted {
		t.Fatalf("unexpected volume/muted: %+v", st)
	}
	if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "status unavailable") {
		t.Fatalf("expected warning mentioning status unavailable, got %v", st.Warnings)
	}
}

func TestPactlStatusRecordsWarningOnListSourcesFailure(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "pactl get-default-sink":
			return "alsa_output.speaker\n", nil
		case "pactl --format=json list sinks":
			return `[{"index":1,"name":"alsa_output.speaker","description":"Speaker","mute":false,"volume":{"front-left":{"value_percent":"42%"}}}]`, nil
		case "pactl get-default-source":
			return "alsa_input.mic\n", nil
		case "pactl --format=json list sources":
			return "", errors.New("sources failed")
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}
	b, err := audio.PactlFactory(r).New()
	if err != nil {
		t.Fatalf("PactlFactory.New() error: %v", err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status() unexpected error: %v", err)
	}
	if st.Sink == nil || st.Volume != 42 {
		t.Fatalf("unexpected sink status: %+v", st)
	}
	if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "sources failed") {
		t.Fatalf("expected warning mentioning sources failed, got %v", st.Warnings)
	}
}

func TestNormalizeMuteMode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "toggle", false},
		{"toggle", "toggle", false},
		{"on", "1", false},
		{"mute", "1", false},
		{"MUTED", "1", false},
		{"1", "1", false},
		{"true", "1", false},
		{"enable", "1", false},
		{"off", "0", false},
		{"unmute", "0", false},
		{"unmuted", "0", false},
		{"0", "0", false},
		{"false", "0", false},
		{"disable", "0", false},
		{"nope", "", true},
	}
	for _, tc := range cases {
		got, err := audio.NormalizeMuteMode(tc.in)
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "invalid mute mode") {
				t.Errorf("NormalizeMuteMode(%q) expected invalid mute mode error, got %v", tc.in, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("NormalizeMuteMode(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestWpctlWaitsForAsyncVolumeAndMutePropagation(t *testing.T) {
	t.Parallel()
	getCalls := 0
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 40%",
			"wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 15%-",
			"wpctl set-mute @DEFAULT_AUDIO_SINK@ 1":
			return "", nil
		case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
			getCalls++
			switch getCalls {
			case 1:
				return "Volume: 0.50\n", nil // stale after SetVolume(40)
			case 2:
				return "Volume: 0.40\n", nil // settled SetVolume(40)
			case 3:
				return "Volume: 0.50\n", nil // before read in AdjustVolume(-15)
			case 4:
				return "Volume: 0.50\n", nil // stale after AdjustVolume(-15)
			case 5:
				return "Volume: 0.35\n", nil // settled AdjustVolume(-15)
			case 6:
				return "Volume: 0.35\n", nil // stale after SetMute("on")
			default:
				return "Volume: 0.35 [MUTED]\n", nil // settled SetMute("on")
			}
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}

	b, err := audio.WpctlFactory(r).New()
	if err != nil {
		t.Fatalf("WpctlFactory.New() error: %v", err)
	}
	if vol, err := b.SetVolume(40); err != nil || vol != 40 {
		t.Fatalf("SetVolume(40) = (%d, %v), want (40, nil)", vol, err)
	}
	if vol, err := b.AdjustVolume(-15); err != nil || vol != 35 {
		t.Fatalf("AdjustVolume(-15) = (%d, %v), want (35, nil)", vol, err)
	}
	if muted, err := b.SetMute("on"); err != nil || !muted {
		t.Fatalf("SetMute(on) = (%v, %v), want (true, nil)", muted, err)
	}
}

func TestWpctlRetriesDroppedVolumeAdjustment(t *testing.T) {
	t.Parallel()
	setCalls := 0
	r := &fakeRunner{run: func(name string, args ...string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch cmd {
		case "wpctl set-volume -l 1.5 @DEFAULT_AUDIO_SINK@ 10%+":
			setCalls++
			return "", nil
		case "wpctl get-volume @DEFAULT_AUDIO_SINK@":
			if setCalls < 2 {
				return "Volume: 0.40\n", nil // first mutation dropped/overwritten
			}
			return "Volume: 0.50\n", nil // second mutation applied
		default:
			t.Errorf("unexpected command: %q", cmd)
			return "", errors.New("unexpected command")
		}
	}}

	b, err := audio.WpctlFactory(r).New()
	if err != nil {
		t.Fatalf("WpctlFactory.New() error: %v", err)
	}
	vol, err := b.AdjustVolume(10)
	if err != nil || vol != 50 {
		t.Fatalf("AdjustVolume(10) = (%d, %v), want (50, nil)", vol, err)
	}
	if setCalls != 2 {
		t.Fatalf("set-volume calls = %d, want 2", setCalls)
	}
}
