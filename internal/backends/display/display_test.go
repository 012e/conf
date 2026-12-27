package display_test

import (
	"testing"

	"conf/internal/backends/display"
)

func TestParseXrandrOutputs(t *testing.T) {
	sample := `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 344mm x 193mm
   1920x1080     60.00*+  60.00
   1680x1050     60.00
HDMI-1 disconnected (normal left inverted right x axis y axis)
`
	outs := display.ParseXrandrOutputs(sample)
	if len(outs) != 2 {
		t.Fatalf("expected 2 outputs, got %d: %+v", len(outs), outs)
	}
	if !outs[0].Connected || !outs[0].Primary || outs[0].Resolution != "1920x1080" || outs[0].Refresh != "60.00Hz" {
		t.Fatalf("unexpected primary output: %+v", outs[0])
	}
	if outs[1].Connected {
		t.Fatalf("expected HDMI-1 disconnected")
	}
}

func TestParseDPMS(t *testing.T) {
	sample := `Screen Saver:
  prefer blanking:  yes    allow exposures:  yes
  timeout:  600    cycle:  600
DPMS (Display Power Management Signaling):
  Standby: 0    Suspend: 0    Off: 300
  DPMS is Enabled
  Monitor is On
`
	st := display.ParseDPMS(sample)
	if !st.Enabled || !st.ScreenSaver || st.OffSec != 300 || st.Monitor != "On" {
		t.Fatalf("unexpected DPMS state: %+v", st)
	}
}

func TestComputeBrightness(t *testing.T) {
	raw, err := display.ComputeBrightness("+10%", 500, 1000)
	if err != nil || raw != 600 {
		t.Fatalf("expected 600, got %d err=%v", raw, err)
	}
	raw, err = display.ComputeBrightness("50%", 500, 1000)
	if err != nil || raw != 500 {
		t.Fatalf("expected 500, got %d err=%v", raw, err)
	}
}
