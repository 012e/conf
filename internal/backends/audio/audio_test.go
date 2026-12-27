package audio_test

import (
	"testing"

	"conf/internal/backends/audio"
	"conf/internal/domain"
)

func TestParseVolumeSpec(t *testing.T) {
	cases := []struct {
		in   string
		pct  int
		rel  bool
		fail bool
	}{
		{"50%", 50, false, false},
		{"60", 60, false, false},
		{"0.45", 45, false, false},
		{"+5%", 5, true, false},
		{"-10%", -10, true, false},
		{"200%", 0, false, true},
		{"abc", 0, false, true},
	}
	for _, tc := range cases {
		got, err := audio.ParseVolumeSpec(tc.in)
		if tc.fail {
			if err == nil {
				t.Errorf("ParseVolumeSpec(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVolumeSpec(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got.Percent != tc.pct || got.Relative != tc.rel {
			t.Errorf("ParseVolumeSpec(%q) = %+v, want pct=%d rel=%v", tc.in, got, tc.pct, tc.rel)
		}
	}
}

func TestParseWpctlStatusAndVolume(t *testing.T) {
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
