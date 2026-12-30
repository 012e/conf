package display_test

import (
	"testing"

	"conf/internal/backends/display"
)

func TestParseXrandrOutputs(t *testing.T) {
	t.Parallel()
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

func TestParseXrandrOutputsRefreshAfterPreferred(t *testing.T) {
	t.Parallel()
	sample := `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 344mm x 193mm
   1920x1080     60.00 +  60.00* 
   1680x1050     60.00  
DP-1 connected 2560x1440+1920+0 (normal left inverted right x axis y axis) 600mm x 340mm
   2560x1440     59.95 +  120.00   144.00*  60.00
`
	outs := display.ParseXrandrOutputs(sample)
	if len(outs) != 2 {
		t.Fatalf("expected 2 outputs, got %d: %+v", len(outs), outs)
	}
	if outs[0].Refresh != "60.00Hz" {
		t.Fatalf("eDP-1 refresh = %q, want 60.00Hz", outs[0].Refresh)
	}
	if outs[1].Refresh != "144.00Hz" {
		t.Fatalf("DP-1 refresh = %q, want 144.00Hz", outs[1].Refresh)
	}
}
