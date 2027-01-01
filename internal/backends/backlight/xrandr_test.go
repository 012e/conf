package backlight_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"conf/internal/backends/backlight"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeXrandrRunner struct {
	hasXrandr bool
	verbose   string
	queryErr  error
	setErr    error
	calls     [][]string
	onSet     func(output, brightness string)
}

func (f *fakeXrandrRunner) LookPath(name string) (string, error) {
	if name == "xrandr" && f.hasXrandr {
		return "/usr/bin/xrandr", nil
	}
	return "", errors.New("not found")
}

func (f *fakeXrandrRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name != "xrandr" {
		return "", errors.New("unexpected command")
	}
	if len(args) == 1 && args[0] == "--verbose" {
		if f.queryErr != nil {
			return "", f.queryErr
		}
		return f.verbose, nil
	}
	if len(args) == 4 && args[0] == "--output" && args[2] == "--brightness" {
		if f.setErr != nil {
			return "", f.setErr
		}
		if f.onSet != nil {
			f.onSet(args[1], args[3])
		}
		return "", nil
	}
	return "", fmt.Errorf("unexpected xrandr args: %v", args)
}

func makeEnvLookup(vals map[string]string) func(string) string {
	return func(k string) string {
		return vals[k]
	}
}

func TestParseXrandrBrightness(t *testing.T) {
	t.Parallel()
	t.Run("single output", func(t *testing.T) {
		t.Parallel()
		out := `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (0x45) normal (normal) 344mm x 193mm
	Identifier: 0x42
	Gamma:      1.0:1.0:1.0
	Brightness: 0.75
  1920x1080 (0x45) 138.780MHz *current +preferred
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "eDP-1", Primary: true, Brightness: 0.75},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("multi monitor with primary", func(t *testing.T) {
		t.Parallel()
		out := `HDMI-1 connected 2560x1440+0+0 (0x46) normal
	Brightness: 0.80
DP-1 connected primary 1920x1080+2560+0 (0x47) normal
	Brightness: 0.50
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "HDMI-1", Primary: false, Brightness: 0.80},
			{Name: "DP-1", Primary: true, Brightness: 0.50},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("primary connected but off and secondary active", func(t *testing.T) {
		t.Parallel()
		out := `eDP-1 connected primary (normal)
	Identifier: 0x42
HDMI-1 connected 1920x1080+0+0 (0x46) normal
	Brightness: 0.90
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "HDMI-1", Primary: false, Brightness: 0.90},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("no primary", func(t *testing.T) {
		t.Parallel()
		out := `DP-1 connected 1920x1080+0+0 (0x47) normal
	Brightness: 1.0
HDMI-1 connected 1920x1080+1920+0 (0x48) normal
	Brightness: 0.6
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "DP-1", Primary: false, Brightness: 1.0},
			{Name: "HDMI-1", Primary: false, Brightness: 0.6},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("disconnected and unknown connection outputs ignored", func(t *testing.T) {
		t.Parallel()
		out := `DP-1 disconnected (normal)
	Brightness: 1.0
VGA-1 unknown connection (normal)
	Brightness: 0.5
eDP-1 connected 1920x1080+0+0 (0x45) normal
	Brightness: 0.42
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "eDP-1", Primary: false, Brightness: 0.42},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("CRLF line endings", func(t *testing.T) {
		t.Parallel()
		out := "eDP-1 connected primary 1920x1080+0+0\r\n\tBrightness: 0.65\r\n"
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "eDP-1", Primary: true, Brightness: 0.65},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("malformed or negative brightness ignored and duplicate uses first", func(t *testing.T) {
		t.Parallel()
		out := `DP-1 connected 1920x1080+0+0
	Brightness: NaN
	Brightness: -0.5
	Brightness: bad
	Brightness: 0.70
	Brightness: 0.20
`
		got := backlight.ParseXrandrBrightness(out)
		want := []backlight.XrandrBrightnessOutput{
			{Name: "DP-1", Primary: false, Brightness: 0.70},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

func TestXrandrProbeFailures(t *testing.T) {
	t.Parallel()
	verbose := "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 1.0\n"

	t.Run("DISPLAY unset does not call xrandr", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{hasXrandr: true, verbose: verbose}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{}), "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "DISPLAY is unset") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if len(r.calls) != 0 {
			t.Fatalf("expected xrandr not to be called when DISPLAY is unset, got %v", r.calls)
		}
	})

	t.Run("xrandr missing from PATH", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{hasXrandr: false}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "not found in PATH") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindMissing || res.Tool != "xrandr" {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("xrandr query error", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{hasXrandr: true, queryErr: errors.New("can't open display")}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "xrandr query failed") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindUnavailable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("no active outputs", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{hasXrandr: true, verbose: "HDMI-1 disconnected\n"}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "no active xrandr outputs") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
		if res.Kind != registry.KindNotApplicable {
			t.Errorf("unexpected failure kind: %+v", res)
		}
	})

	t.Run("requested output missing or inactive", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{hasXrandr: true, verbose: verbose}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "HDMI-2")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "HDMI-2") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})

	t.Run("Wayland session", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "XWAYLAND0 connected primary 1920x1080+0+0\n\tBrightness: 1.0\n",
		}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{
			"DISPLAY":         ":0",
			"WAYLAND_DISPLAY": "wayland-0",
		}), "")
		res := f.Probe()
		if res.OK || !strings.Contains(res.Reason, "Wayland session") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})
}

func TestXrandrProbeSuccesses(t *testing.T) {
	t.Parallel()
	t.Run("single output", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "eDP-1 connected 1920x1080+0+0\n\tBrightness: 1.0\n",
		}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
		res := f.Probe()
		if !res.OK || !strings.Contains(res.Reason, "eDP-1") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})

	t.Run("primary preferred over earlier non-primary", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "HDMI-1 connected 1920x1080+0+0\n\tBrightness: 1.0\nDP-1 connected primary 2560x1440+1920+0\n\tBrightness: 0.8\n",
		}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
		res := f.Probe()
		if !res.OK || !strings.Contains(res.Reason, "DP-1") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})

	t.Run("explicit default output", func(t *testing.T) {
		t.Parallel()
		r := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "HDMI-1 connected 1920x1080+0+0\n\tBrightness: 1.0\nDP-1 connected primary 2560x1440+1920+0\n\tBrightness: 0.8\n",
		}
		f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "HDMI-1")
		res := f.Probe()
		if !res.OK || !strings.Contains(res.Reason, "HDMI-1") {
			t.Fatalf("unexpected probe result: %+v", res)
		}
	})
}

func TestXrandrGetSetAndAdjustBrightness(t *testing.T) {
	t.Parallel()
	currentBrightness := "0.50"
	var r *fakeXrandrRunner
	r = &fakeXrandrRunner{
		hasXrandr: true,
		verbose:   "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 0.50\n",
		onSet: func(_ string, brightness string) {
			currentBrightness = brightness
			r.verbose = fmt.Sprintf("eDP-1 connected primary 1920x1080+0+0\n\tBrightness: %s\n", currentBrightness)
		},
	}

	f := backlight.XrandrFactoryWithEnv(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), "")
	b, err := f.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	st, err := b.GetBrightness()
	if err != nil {
		t.Fatalf("GetBrightness: %v", err)
	}
	if st.Backend != "xrandr" || st.Device != "eDP-1" || st.Percent != 50 || st.Raw != 50 || st.Max != 100 {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	for _, tc := range []struct {
		pct     int
		wantVal string
	}{
		{1, "0.01"},
		{50, "0.50"},
		{100, "1.00"},
	} {
		st, err = b.SetBrightness(tc.pct)
		if err != nil {
			t.Fatalf("SetBrightness(%d): %v", tc.pct, err)
		}
		if st.Backend != "xrandr" || st.Device != "eDP-1" || st.Percent != tc.pct || st.Raw != tc.pct || st.Max != 100 {
			t.Fatalf("SetBrightness(%d) state = %+v", tc.pct, st)
		}
		wantCall := []string{"xrandr", "--output", "eDP-1", "--brightness", tc.wantVal}
		setCall := r.calls[len(r.calls)-2]
		if !reflect.DeepEqual(setCall, wantCall) {
			t.Fatalf("SetBrightness(%d) call = %v, want %v", tc.pct, setCall, wantCall)
		}
	}

	// Invalid percentages must fail before invoking xrandr.
	callsBefore := len(r.calls)
	for _, badPct := range []int{0, -5, 101} {
		if _, err := b.SetBrightness(badPct); err == nil {
			t.Fatalf("SetBrightness(%d) expected error, got nil", badPct)
		}
	}
	if len(r.calls) != callsBefore {
		t.Fatalf("invalid SetBrightness invoked xrandr: %v", r.calls[callsBefore:])
	}

	// AdjustBrightness from 50%.
	_, _ = b.SetBrightness(50)
	st, err = b.AdjustBrightness(10)
	if err != nil || st.Percent != 60 {
		t.Fatalf("AdjustBrightness(+10) = %+v, err=%v", st, err)
	}
	st, err = b.AdjustBrightness(-10)
	if err != nil || st.Percent != 50 {
		t.Fatalf("AdjustBrightness(-10) = %+v, err=%v", st, err)
	}
	st, err = b.AdjustBrightness(80)
	if err != nil || st.Percent != 100 {
		t.Fatalf("AdjustBrightness(+80) clamp = %+v, err=%v", st, err)
	}
	st, err = b.AdjustBrightness(-200)
	if err != nil || st.Percent != 1 {
		t.Fatalf("AdjustBrightness(-200) clamp = %+v, err=%v", st, err)
	}

	// AdjustBrightness from 0.0 (e.g. uninitialized/dark) and from >1.0 (e.g. 1.2).
	r.verbose = "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 0.0\n"
	st, err = b.AdjustBrightness(10)
	if err != nil || st.Percent != 10 {
		t.Fatalf("AdjustBrightness(+10 from 0.0) = %+v, err=%v", st, err)
	}
	r.verbose = "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 1.20\n"
	st, err = b.AdjustBrightness(-10)
	if err != nil || st.Percent != 100 {
		t.Fatalf("AdjustBrightness(-10 from 1.20) = %+v, err=%v", st, err)
	}

	// Set error wrapping.
	r.setErr = errors.New("xrandr failed")
	if _, err := b.SetBrightness(50); err == nil || !strings.Contains(err.Error(), "xrandr set brightness failed") {
		t.Fatalf("expected wrapped SetBrightness error, got %v", err)
	}
	if _, err := b.AdjustBrightness(10); err == nil || !strings.Contains(err.Error(), "xrandr set brightness failed") {
		t.Fatalf("expected wrapped AdjustBrightness error, got %v", err)
	}
}

func TestXrandrFactoryWithEnvFuncLazyOutput(t *testing.T) {
	t.Parallel()
	r := &fakeXrandrRunner{
		hasXrandr: true,
		verbose:   "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 0.40\nHDMI-1 connected 1920x1080+1920+0\n\tBrightness: 0.80\n",
	}

	selected := "missing_out"
	f := backlight.XrandrFactoryWithEnvFunc(r, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), func() string { return selected })
	if res := f.Probe(); res.OK {
		t.Fatalf("expected probe failure for %q, got %+v", selected, res)
	}

	selected = "HDMI-1"
	if res := f.Probe(); !res.OK {
		t.Fatalf("expected probe OK after dynamic output update, got %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := b.GetBrightness()
	if err != nil {
		t.Fatalf("GetBrightness: %v", err)
	}
	if st.Backend != "xrandr" || st.Device != "HDMI-1" || st.Percent != 80 {
		t.Fatalf("unexpected state: %+v", st)
	}

	nilFn := backlight.XrandrFactoryWithEnvFunc(r, nil, nil)
	if res := nilFn.Probe(); !res.OK && strings.Contains(res.Reason, "panic") {
		t.Fatalf("unexpected panic/error with nil callbacks: %+v", res)
	}
}

func TestBacklightRegistryPriorityAndXrandrFallback(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	writeFakeSysfsDevice(t, base, "intel_backlight", "500", "1000")

	t.Run("prefers logind over sysfs and xrandr", func(t *testing.T) {
		t.Parallel()
		busctlR := &fakeBusctlRunner{
			hasBusctl: true,
			propOut:   "b true\n(so) \"seat0\" \"/org/freedesktop/login1/seat/seat0\"\n",
		}
		xrR := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 1.0\n",
		}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(busctlR, base, ""))
		reg.Register(backlight.SysfsFactoryWithBase(base, ""))
		reg.Register(backlight.XrandrFactoryWithEnv(xrR, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "logind" {
			t.Fatalf("selected = %q, want logind", name)
		}

		_, overrideName, err := reg.Detect("xrandr")
		if err != nil {
			t.Fatalf("Detect(xrandr): %v", err)
		}
		if overrideName != "xrandr" {
			t.Fatalf("override selected = %q, want xrandr", overrideName)
		}
	})

	t.Run("prefers sysfs over xrandr when logind unavailable", func(t *testing.T) {
		t.Parallel()
		busctlR := &fakeBusctlRunner{hasBusctl: false}
		xrR := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "eDP-1 connected primary 1920x1080+0+0\n\tBrightness: 1.0\n",
		}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(busctlR, base, ""))
		reg.Register(backlight.SysfsFactoryWithBase(base, ""))
		reg.Register(backlight.XrandrFactoryWithEnv(xrR, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "sysfs" {
			t.Fatalf("selected = %q, want sysfs", name)
		}
	})

	t.Run("falls back to xrandr when no sysfs backlight exists", func(t *testing.T) {
		t.Parallel()
		emptyBase := t.TempDir()
		busctlR := &fakeBusctlRunner{hasBusctl: true}
		xrR := &fakeXrandrRunner{
			hasXrandr: true,
			verbose:   "HDMI-1 connected primary 1920x1080+0+0\n\tBrightness: 1.0\n",
		}
		reg := registry.New[domain.Backlight]("backlight")
		reg.Register(backlight.LogindFactoryWithBase(busctlR, emptyBase, ""))
		reg.Register(backlight.SysfsFactoryWithBase(emptyBase, ""))
		reg.Register(backlight.XrandrFactoryWithEnv(xrR, makeEnvLookup(map[string]string{"DISPLAY": ":0"}), ""))

		_, name, err := reg.Detect("")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if name != "xrandr" {
			t.Fatalf("selected = %q, want xrandr", name)
		}
	})
}
