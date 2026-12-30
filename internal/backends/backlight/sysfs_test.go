package backlight_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/backlight"
)

func TestComputeAbsoluteBrightness(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		percent int
		max     int
		want    int
		wantErr bool
	}{
		{name: "50%", percent: 50, max: 1000, want: 500},
		{name: "90%", percent: 90, max: 1000, want: 900},
		{name: "min 1%", percent: 1, max: 1000, want: 10},
		{name: "max 100%", percent: 100, max: 1000, want: 1000},
		{name: "small max clamps raw to 1", percent: 1, max: 10, want: 1},
		{name: "below min 0%", percent: 0, max: 1000, wantErr: true},
		{name: "negative", percent: -10, max: 1000, wantErr: true},
		{name: "above max 101%", percent: 101, max: 1000, wantErr: true},
		{name: "invalid max 0", percent: 50, max: 0, wantErr: true},
		{name: "invalid max negative", percent: 50, max: -1, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := backlight.ComputeAbsoluteBrightness(tc.percent, tc.max)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %d", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestComputeAdjustedBrightness(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		delta   int
		cur     int
		max     int
		want    int
		wantErr bool
	}{
		{name: "up 10%", delta: 10, cur: 500, max: 1000, want: 600},
		{name: "down 10%", delta: -10, cur: 500, max: 1000, want: 400},
		{name: "clamp at 1%", delta: -80, cur: 500, max: 1000, want: 10},
		{name: "clamp at 100%", delta: 80, cur: 500, max: 1000, want: 1000},
		{name: "small max clamps raw to 1", delta: -50, cur: 2, max: 10, want: 1},
		{name: "invalid max 0", delta: 10, cur: 0, max: 0, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := backlight.ComputeAdjustedBrightness(tc.delta, tc.cur, tc.max)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %d", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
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

	st, err = b.SetBrightness(60)
	if err != nil {
		t.Fatalf("SetBrightness(60): %v", err)
	}
	if st.Backend != "sysfs" || st.Raw != 600 || st.Percent != 60 {
		t.Fatalf("unexpected state after SetBrightness(60): %+v", st)
	}

	st, err = b.AdjustBrightness(10)
	if err != nil {
		t.Fatalf("AdjustBrightness(10): %v", err)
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

	st, err = b.AdjustBrightness(-20)
	if err != nil {
		t.Fatalf("AdjustBrightness(-20): %v", err)
	}
	if st.Raw != 500 || st.Percent != 50 {
		t.Fatalf("unexpected state after AdjustBrightness(-20): %+v", st)
	}

	st, err = b.AdjustBrightness(100)
	if err != nil {
		t.Fatalf("AdjustBrightness(100): %v", err)
	}
	if st.Raw != 1000 || st.Percent != 100 {
		t.Fatalf("expected clamped 100%%, got %+v", st)
	}

	st, err = b.AdjustBrightness(-200)
	if err != nil {
		t.Fatalf("AdjustBrightness(-200): %v", err)
	}
	if st.Raw != 10 || st.Percent != 1 {
		t.Fatalf("expected clamped 1%%, got %+v", st)
	}

	for _, badPct := range []int{0, 101} {
		if _, err := b.SetBrightness(badPct); err == nil {
			t.Fatalf("SetBrightness(%d) expected error, got nil", badPct)
		}
		data, err := os.ReadFile(filepath.Join(devDir, "brightness"))
		if err != nil {
			t.Fatalf("read brightness file: %v", err)
		}
		if strings.TrimSpace(string(data)) != "10" {
			t.Fatalf("invalid SetBrightness(%d) modified sysfs to %q", badPct, string(data))
		}
	}
}

func TestSysfsFactoryWithBaseFuncLazyDevice(t *testing.T) {
	t.Parallel()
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
