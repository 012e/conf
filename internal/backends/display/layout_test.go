package display

import (
	"testing"

	"conf/internal/domain"
)

const layoutVerboseFixture = `Screen 0: minimum 320 x 200, current 4480 x 1440, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+360 (0x45) normal (normal left inverted right x axis y axis) 344mm x 193mm
	EDID: 
		00ffffffffffff0006af3d4000000000
		011a0104a5221378026fb1a7554c9e25
		0c505400000001010101010101010101
		010101010101b43b804a71383440503c
		680058c11000001a0000000000000000
		00000000000000000000000000000000
		00000000000000000000000000000000
		000000000000000000000000000000aa
  1920x1080 (0x45) 138.700MHz -HSync -VSync *current +preferred
        h: width  1920 start 1968 end 2000 total 2080 skew    0 clock  66.68KHz
        v: height 1080 start 1083 end 1088 total 1111           clock  60.00Hz
DP-1 connected 2560x1440+1920+0 (0x46) normal (normal left inverted right x axis y axis) 597mm x 336mm
	EDID: 
		00ffffffffffff0010ac72a0534e3132
		201e0104a53c22783a6fb1a7554c9e25
		0c5054a54b00714f8180a940b300d1c0
		010101010101565e00a0a0a029503020
		350055502100001a000000ff00414243
		4445313233340a202020000000fc0044
		454c4c0a202020202020202000000000
		000000000000000000000000000000bb
  2560x1440 (0x46) 241.500MHz +HSync -VSync *current +preferred
        h: width  2560 start 2608 end 2640 total 2720 skew    0 clock  88.79KHz
        v: height 1440 start 1443 end 1448 total 1481           clock  59.95Hz
HDMI-1 connected (normal left inverted right x axis y axis)
	EDID: 
		00ffffffffffff0010ac72a0534e3133
		201e0104a53c22783a6fb1a7554c9e25
		0c5054a54b00714f8180a940b300d1c0
		010101010101565e00a0a0a029503020
		350055502100001a000000ff0048444d
		493030310a2020202020000000fc0048
		444d490a202020202020202000000000
		000000000000000000000000000000cc
  1920x1080 (0x47) 148.500MHz +HSync +VSync +preferred
        h: width  1920 start 2008 end 2052 total 2200 skew    0 clock  67.50KHz
        v: height 1080 start 1084 end 1089 total 1125           clock  60.00Hz
DP-2 disconnected (normal left inverted right x axis y axis)
`

func TestScreensFromVerbose(t *testing.T) {
	t.Parallel()
	screens, err := screensFromVerbose(layoutVerboseFixture, false, func(string) bool { return false })
	if err != nil {
		t.Fatalf("screensFromVerbose error: %v", err)
	}
	if len(screens) != 3 {
		t.Fatalf("expected 3 connected screens, got %d: %+v", len(screens), screens)
	}

	edp := screens[0]
	if edp.Name != "eDP-1" || !edp.Enabled || !edp.Primary || edp.X != 0 || edp.Y != 360 || edp.Width != 1920 || edp.Height != 1080 || edp.Refresh != "60.00" || edp.Rotate != "normal" {
		t.Fatalf("unexpected eDP-1: %+v", edp)
	}

	dp := screens[1]
	if dp.Name != "DP-1" || !dp.Enabled || dp.Primary || dp.X != 1920 || dp.Y != 0 || dp.Width != 2560 || dp.Height != 1440 {
		t.Fatalf("unexpected DP-1: %+v", dp)
	}

	hdmi := screens[2]
	if hdmi.Name != "HDMI-1" || hdmi.Enabled || hdmi.Width != 1920 || hdmi.Height != 1080 || hdmi.Refresh != "60.00" {
		t.Fatalf("unexpected disabled HDMI-1 (should capture preferred mode): %+v", hdmi)
	}
}

func TestBuildLayoutTargetNormalizesAndValidates(t *testing.T) {
	t.Parallel()
	cur, _, err := parseXrandrVerboseOrdered(layoutVerboseFixture, false, func(string) bool { return false })
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	// Reject disabling all screens.
	_, err = buildLayoutTarget(cur, []domain.DisplayScreen{
		{Name: "eDP-1", Enabled: false},
		{Name: "DP-1", Enabled: false},
		{Name: "HDMI-1", Enabled: false},
	})
	if err == nil {
		t.Fatal("expected error when all screens are disabled")
	}

	// Move DP-1 to negative X and rotate left, flip primary to DP-1, turn off eDP-1.
	target, err := buildLayoutTarget(cur, []domain.DisplayScreen{
		{Name: "eDP-1", Enabled: false},
		{Name: "DP-1", Enabled: true, Primary: true, X: -1440, Y: -100, Width: 2560, Height: 1440, Refresh: "59.95", Rotate: "left"},
		{Name: "HDMI-1", Enabled: true, Primary: false, X: 0, Y: 0, Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "normal"},
	})
	if err != nil {
		t.Fatalf("buildLayoutTarget error: %v", err)
	}

	if !target["eDP-1"].isOff() {
		t.Fatalf("expected eDP-1 off, got %+v", target["eDP-1"].Options)
	}
	dp := target["DP-1"]
	if dp.Options["pos"] != "0x0" || dp.Options["rotate"] != "left" {
		t.Fatalf("unexpected DP-1 options: %+v", dp.Options)
	}
	if _, ok := dp.Options["primary"]; !ok {
		t.Fatalf("expected DP-1 primary: %+v", dp.Options)
	}
	hdmi := target["HDMI-1"]
	if hdmi.Options["pos"] != "1440x100" {
		t.Fatalf("expected HDMI-1 shifted to 1440x100, got %+v", hdmi.Options)
	}
}
