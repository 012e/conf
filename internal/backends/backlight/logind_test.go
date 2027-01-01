package backlight_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"conf/internal/backends/backlight"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeBusctlRunner struct {
	hasBusctl bool
	propOut   string
	propErr   error
	callErr   error
	baseDir   string
	calls     [][]string
}

func (f *fakeBusctlRunner) LookPath(name string) (string, error) {
	if name == "busctl" && f.hasBusctl {
		return "/usr/bin/busctl", nil
	}
	return "", errors.New("not found")
}

func (f *fakeBusctlRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name != "busctl" {
		return "", errors.New("unexpected command")
	}
	if len(args) > 0 && args[0] == "get-property" {
		if f.propErr != nil {
			return "", f.propErr
		}
		return f.propOut, nil
	}
	if len(args) >= 8 && args[0] == "call" && args[4] == "SetBrightness" {
		if f.callErr != nil {
			return "", f.callErr
		}
		if f.baseDir != "" {
			dev := args[7]
			val := args[8]
			if err := os.WriteFile(filepath.Join(f.baseDir, dev, "brightness"), []byte(val+"\n"), 0o644); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	return "", errors.New("unexpected busctl args")
}

func writeFakeSysfsDevice(t *testing.T, base, dev, cur, maxVal string) {
	t.Helper()
	dir := filepath.Join(base, dev)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brightness"), []byte(cur+"\n"), 0o644); err != nil {
		t.Fatalf("write brightness: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "max_brightness"), []byte(maxVal+"\n"), 0o644); err != nil {
		t.Fatalf("write max_brightness: %v", err)
	}
}

func TestLogindProbeFailures(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeFakeSysfsDevice(t, base, "intel_backlight", "500", "1000")

	t.Run("missing busctl", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{hasBusctl: false}
		f := backlight.LogindFactoryWithBase(r, base, "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "not found in PATH") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindMissing || res.Tool != "busctl" {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("empty baseDir does not call busctl", func(t *testing.T) {
		t.Parallel()
		emptyBase := t.TempDir()
		r := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b true\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		}
		f := backlight.LogindFactoryWithBase(r, emptyBase, "")
		res := f.Probe()
		if res.OK {
			t.Fatalf("expected probe failure, got %+v", res)
		}
		if res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
		if len(r.calls) != 0 {
			t.Fatalf("expected busctl not to be called when no backlight exists, got %v", r.calls)
		}
	})

	t.Run("missing requested device", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{hasBusctl: true}
		f := backlight.LogindFactoryWithBase(r, base, "amdgpu_bl0")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "amdgpu_bl0") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if len(r.calls) != 0 {
			t.Fatalf("expected busctl not to be called for missing device, got %v", r.calls)
		}
	})

	t.Run("busctl get-property error", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{hasBusctl: true, propErr: errors.New("dbus unavailable")}
		f := backlight.LogindFactoryWithBase(r, base, "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "systemd-logind session unavailable") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})

	t.Run("inactive session", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b false\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		}
		f := backlight.LogindFactoryWithBase(r, base, "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "not active") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindUnavailable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("unseated session", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b true\n(so) \"\" \"/\"\n",
		}
		f := backlight.LogindFactoryWithBase(r, base, "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "no seat") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	for _, bad := range []string{
		"b true\n",
		"s invalid\n(so) \"seat0\" \"/\"\n",
		"b true\ns \"seat0\"\n",
		"b true\n(so) unquoted\n",
	} {
		t.Run("malformed output", func(t *testing.T) {
			t.Parallel()
			r := &fakeBusctlRunner{hasBusctl: true, propOut: bad}
			f := backlight.LogindFactoryWithBase(r, base, "")
			res := f.Probe()
			if res.OK || !strings.Contains(res.Reason, "probe failed") {
				t.Fatalf("unexpected probe result for %q: %+v", bad, res)
			}
		})
	}
}

func TestLogindGetAndSetBrightness(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeFakeSysfsDevice(t, base, "intel_backlight", "500", "1000")

	r := &fakeBusctlRunner{
		hasBusctl: true,
		propOut:   "b true\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		baseDir:   base,
	}
	f := backlight.LogindFactoryWithBase(r, base, "")
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected probe OK, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	st, err := b.GetBrightness()
	if err != nil {
		t.Fatalf("GetBrightness: %v", err)
	}
	if st.Backend != "logind" || st.Device != "intel_backlight" || st.Raw != 500 || st.Max != 1000 || st.Percent != 50 {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	st, err = b.SetBrightness(90)
	if err != nil {
		t.Fatalf("SetBrightness(90): %v", err)
	}
	if st.Backend != "logind" || st.Raw != 900 || st.Percent != 90 {
		t.Fatalf("unexpected state after 90: %+v", st)
	}
	wantCall := []string{
		"busctl", "call",
		"org.freedesktop.login1",
		"/org/freedesktop/login1/session/auto",
		"org.freedesktop.login1.Session",
		"SetBrightness", "ssu", "backlight", "intel_backlight", "900",
	}
	lastCall := r.calls[len(r.calls)-1]
	if !reflect.DeepEqual(lastCall, wantCall) {
		t.Fatalf("busctl call = %v, want %v", lastCall, wantCall)
	}

	st, err = b.AdjustBrightness(10)
	if err != nil {
		t.Fatalf("AdjustBrightness(10): %v", err)
	}
	if st.Raw != 1000 || st.Percent != 100 {
		t.Fatalf("unexpected state after +10%%: %+v", st)
	}

	st, err = b.AdjustBrightness(-10)
	if err != nil {
		t.Fatalf("AdjustBrightness(-10): %v", err)
	}
	if st.Raw != 900 || st.Percent != 90 {
		t.Fatalf("unexpected state after -10%%: %+v", st)
	}

	st, err = b.AdjustBrightness(50)
	if err != nil {
		t.Fatalf("AdjustBrightness(50): %v", err)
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

	callsBefore := len(r.calls)
	for _, badPct := range []int{0, 101} {
		if _, err := b.SetBrightness(badPct); err == nil {
			t.Fatalf("SetBrightness(%d) expected error, got nil", badPct)
		}
	}
	if len(r.calls) != callsBefore {
		t.Fatalf("invalid SetBrightness invoked busctl: %v", r.calls[callsBefore:])
	}

	r.callErr = errors.New("access denied")
	if _, err := b.SetBrightness(50); err == nil || !strings.Contains(err.Error(), "systemd-logind SetBrightness failed") {
		t.Fatalf("expected wrapped SetBrightness error, got %v", err)
	}
	if _, err := b.AdjustBrightness(10); err == nil || !strings.Contains(err.Error(), "systemd-logind SetBrightness failed") {
		t.Fatalf("expected wrapped AdjustBrightness error, got %v", err)
	}
}

func TestLogindFactoryWithBaseFuncLazyDevice(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeFakeSysfsDevice(t, base, "intel_backlight", "200", "1000")
	writeFakeSysfsDevice(t, base, "amdgpu_bl0", "800", "1000")

	r := &fakeBusctlRunner{
		hasBusctl: true,
		propOut:   "b true\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		baseDir:   base,
	}

	selected := "missing_dev"
	f := backlight.LogindFactoryWithBaseFunc(r, base, func() string { return selected })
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
	if st.Backend != "logind" || st.Device != "amdgpu_bl0" || st.Raw != 800 {
		t.Fatalf("unexpected state: %+v", st)
	}

	nilFn := backlight.LogindFactoryWithBaseFunc(r, base, nil)
	if res := nilFn.Probe(); !res.OK {
		t.Fatalf("expected probe OK with nil callback, got %+v", res)
	}
}

func TestBacklightRegistryPrefersLogindAndFallsBackToSysfs(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeFakeSysfsDevice(t, base, "intel_backlight", "500", "1000")

	t.Run("prefers logind when active seated session", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b true\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(r, base, ""))
		reg.Register(backlight.SysfsFactoryWithBase(base, ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "logind" {
			t.Fatalf("selected = %q, want logind", name)
		}
	})

	t.Run("falls back to sysfs when logind unseated", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b true\n(so) \"\" \"/\"\n",
		}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(r, base, ""))
		reg.Register(backlight.SysfsFactoryWithBase(base, ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "sysfs" {
			t.Fatalf("selected = %q, want sysfs", name)
		}
	})

	t.Run("falls back to sysfs when busctl missing", func(t *testing.T) {
		t.Parallel()
		r := &fakeBusctlRunner{hasBusctl: false}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(r, base, ""))
		reg.Register(backlight.SysfsFactoryWithBase(base, ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "sysfs" {
			t.Fatalf("selected = %q, want sysfs", name)
		}
	})
}
