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
	raw, err = backlight.ComputeBrightness("-10%", 500, 1000)
	if err != nil || raw != 400 {
		t.Fatalf("expected 400, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("50%", 500, 1000)
	if err != nil || raw != 500 {
		t.Fatalf("expected 500, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("90", 500, 1000)
	if err != nil || raw != 900 {
		t.Fatalf("expected 900, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("+10", 500, 1000)
	if err != nil || raw != 600 {
		t.Fatalf("expected 600, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("-10", 500, 1000)
	if err != nil || raw != 400 {
		t.Fatalf("expected 400, got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("0%", 500, 1000)
	if err != nil || raw != 10 {
		t.Fatalf("expected clamped 1%% (10), got %d err=%v", raw, err)
	}
	raw, err = backlight.ComputeBrightness("200%", 500, 1000)
	if err != nil || raw != 1000 {
		t.Fatalf("expected clamped 100%% (1000), got %d err=%v", raw, err)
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
	if st.Backend != "sysfs" || st.Device != "intel_backlight" || st.Raw != 500 || st.Max != 1000 || st.Percent != 50 {
		t.Fatalf("unexpected brightness state: %+v", st)
	}

	st, err = b.SetBrightness("+20%")
	if err != nil {
		t.Fatalf("SetBrightness: %v", err)
	}
	if st.Backend != "sysfs" || st.Raw != 700 || st.Percent != 70 {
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

func TestSysfsFactoryWithBaseFuncLazyDevice(t *testing.T) {
	base := t.TempDir()
	for _, dev := range []struct {
		name string
		cur  string
	}{
		{"intel_backlight", "200\n"},
		{"amdgpu_bl0", "800\n"},
	} {
		dir := filepath.Join(base, dev.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "brightness"), []byte(dev.cur), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "max_brightness"), []byte("1000\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	selected := "missing_dev"
	f := backlight.SysfsFactoryWithBaseFunc(base, func() string { return selected })
	if res := f.Probe(); res.OK {
		t.Fatalf("expected probe failure for %q, got %+v", selected, res)
	}

	selected = "amdgpu_bl0"
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected probe OK after dynamic device update, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := b.GetBrightness()
	if err != nil {
		t.Fatalf("GetBrightness: %v", err)
	}
	if st.Backend != "sysfs" || st.Device != "amdgpu_bl0" || st.Raw != 800 {
		t.Fatalf("unexpected state: %+v", st)
	}

	// nil callback falls back to auto-discovery.
	nilFn := backlight.SysfsFactoryWithBaseFunc(base, nil)
	if res := nilFn.Probe(); !res.OK {
		t.Fatalf("expected probe OK with nil callback, got %+v", res)
	}
}
