package display_test

import (
	"os"
	"path/filepath"
	"strings"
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

type fakeXsetRunner struct {
	dpmsEnabled bool
	ssEnabled   bool
	calls       [][]string
}

func (f *fakeXsetRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (f *fakeXsetRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "xset" && len(args) == 1 {
		switch args[0] {
		case "q":
			timeout := "0"
			if f.ssEnabled {
				timeout = "600"
			}
			dpms := "DPMS is Disabled"
			if f.dpmsEnabled {
				dpms = "DPMS is Enabled"
			}
			return "Screen Saver:\n  timeout:  " + timeout + "    cycle:  600\nDPMS (Display Power Management Signaling):\n  Standby: 0    Suspend: 0    Off: 300\n  " + dpms + "\n  Monitor is On\n", nil
		case "+dpms":
			f.dpmsEnabled = true
		case "-dpms":
			f.dpmsEnabled = false
		}
	}
	if name == "xset" && len(args) == 2 && args[0] == "s" {
		switch args[1] {
		case "on":
			f.ssEnabled = true
		case "off":
			f.ssEnabled = false
		}
	}
	return "", nil
}

func TestXsetDPMSFactoryWithEnv(t *testing.T) {
	r := &fakeXsetRunner{dpmsEnabled: true, ssEnabled: true}

	noDisplay := display.XsetDPMSFactoryWithEnv(r, func(string) string { return "" })
	if res := noDisplay.Probe(); res.OK {
		t.Fatalf("expected probe failure without DISPLAY, got %+v", res)
	}

	withDisplay := display.XsetDPMSFactoryWithEnv(r, func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	})
	if res := withDisplay.Probe(); !res.OK {
		t.Fatalf("expected probe OK with DISPLAY, got %+v", res)
	}

	b, err := withDisplay.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	st, err := b.SetDPMS("toggle")
	if err != nil {
		t.Fatalf("SetDPMS toggle: %v", err)
	}
	if st.Enabled {
		t.Fatalf("expected DPMS disabled after toggle, got %+v", st)
	}

	st, err = b.SetDPMS("on")
	if err != nil {
		t.Fatalf("SetDPMS on: %v", err)
	}
	if !st.Enabled {
		t.Fatalf("expected DPMS enabled after on, got %+v", st)
	}

	st, err = b.SetScreenSaver("off")
	if err != nil {
		t.Fatalf("SetScreenSaver off: %v", err)
	}
	if st.ScreenSaver {
		t.Fatalf("expected screensaver disabled after off, got %+v", st)
	}

	st, err = b.SetScreenSaver("toggle")
	if err != nil {
		t.Fatalf("SetScreenSaver toggle: %v", err)
	}
	if !st.ScreenSaver {
		t.Fatalf("expected screensaver enabled after toggle, got %+v", st)
	}
}

func TestSysfsBacklightFactoryWithBase(t *testing.T) {
	t.Setenv("DISPLAY", "")
	base := t.TempDir()

	// Empty base directory fails probe.
	empty := display.SysfsBacklightFactoryWithBase(base, "")
	if res := empty.Probe(); res.OK {
		t.Fatalf("expected probe failure for empty baseDir, got %+v", res)
	}

	devDir := filepath.Join(base, "intel_backlight")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "brightness"), []byte("500\n"), 0o644); err != nil {
		t.Fatalf("write brightness: %v", err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "max_brightness"), []byte("1000\n"), 0o644); err != nil {
		t.Fatalf("write max_brightness: %v", err)
	}

	// Missing requested device fails probe.
	missing := display.SysfsBacklightFactoryWithBase(base, "amdgpu_bl0")
	if res := missing.Probe(); res.OK {
		t.Fatalf("expected probe failure for missing device, got %+v", res)
	}

	// Works with DISPLAY="" and defaultDevice="".
	f := display.SysfsBacklightFactoryWithBase(base, "")
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected probe OK with DISPLAY unset, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	st, err := b.GetBrightness()
	if err != nil {
		t.Fatalf("GetBrightness: %v", err)
	}
	if st.Device != "intel_backlight" || st.Raw != 500 || st.Max != 1000 || st.Percent != 50 {
		t.Fatalf("unexpected brightness state: %+v", st)
	}

	st, err = b.SetBrightness("+20%")
	if err != nil {
		t.Fatalf("SetBrightness: %v", err)
	}
	if st.Raw != 700 || st.Percent != 70 {
		t.Fatalf("unexpected updated brightness state: %+v", st)
	}
	data, err := os.ReadFile(filepath.Join(devDir, "brightness"))
	if err != nil {
		t.Fatalf("read brightness file: %v", err)
	}
	if strings.TrimSpace(string(data)) != "700" {
		t.Fatalf("expected brightness file to contain 700, got %q", string(data))
	}
}
