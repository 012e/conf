package backlight_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/backlight"
)

func TestComputeBrightness(t *testing.T) {
	raw, err := backlight.ComputeBrightness("+10%", 500, 1000)
	if err != nil || raw != 600 {
		t.Fatalf("expected 600, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("50%", 500, 1000)
	if err != nil || raw != 500 {
		t.Fatalf("expected 500, got %d err=%v", raw, err)
	}
}

func TestSysfsFactoryWithBase(t *testing.T) {
	t.Setenv("DISPLAY", "")
	base := t.TempDir()

	// Empty base directory fails probe.
	empty := backlight.SysfsFactoryWithBase(base, "")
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
	missing := backlight.SysfsFactoryWithBase(base, "amdgpu_bl0")
	if res := missing.Probe(); res.OK {
		t.Fatalf("expected probe failure for missing device, got %+v", res)
	}

	// Works with DISPLAY="" and defaultDevice="".
	f := backlight.SysfsFactoryWithBase(base, "")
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
