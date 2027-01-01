package backlight

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

const (
	logindBackendName = "logind"
	logindService     = "org.freedesktop.login1"
	logindSession     = "/org/freedesktop/login1/session/auto"
	logindInterface   = "org.freedesktop.login1.Session"
)

var _ domain.Backlight = (*logindBackend)(nil)

// LogindFactory returns the registry factory for systemd-logind backlight control via busctl.
func LogindFactory(r execx.Runner, defaultDevice string) registry.Factory[domain.Backlight] {
	return LogindFactoryWithBase(r, useDefaultBacklightBase, defaultDevice)
}

// LogindFactoryFunc returns the registry factory for systemd-logind backlight control via busctl,
// resolving the default device name lazily via defaultDeviceFn on each Probe/New call.
func LogindFactoryFunc(r execx.Runner, defaultDeviceFn func() string) registry.Factory[domain.Backlight] {
	return LogindFactoryWithBaseFunc(r, useDefaultBacklightBase, defaultDeviceFn)
}

// LogindFactoryWithBase returns the systemd-logind backlight factory reading sysfs state from baseDir.
func LogindFactoryWithBase(r execx.Runner, baseDir, defaultDevice string) registry.Factory[domain.Backlight] {
	return LogindFactoryWithBaseFunc(r, baseDir, func() string { return defaultDevice })
}

// LogindFactoryWithBaseFunc returns the systemd-logind backlight factory reading sysfs state from baseDir,
// resolving the default device name lazily via defaultDeviceFn on each Probe/New call.
func LogindFactoryWithBaseFunc(r execx.Runner, baseDir string, defaultDeviceFn func() string) registry.Factory[domain.Backlight] {
	if r == nil {
		r = execx.Default
	}
	resolveBase := func() string {
		if baseDir != useDefaultBacklightBase {
			return baseDir
		}
		return resolveDefaultBacklightBase()
	}
	resolveDevice := func() string {
		if defaultDeviceFn == nil {
			return ""
		}
		return defaultDeviceFn()
	}
	return registry.Factory[domain.Backlight]{
		Name:     logindBackendName,
		Priority: 90,
		Probe: func() registry.ProbeResult {
			_, name, err := resolveBacklightDir(resolveBase(), resolveDevice())
			if err != nil {
				return backlightProbeFailure(err)
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			out, err := logindObject(r).Properties("Active", "Seat")
			if err != nil {
				return registry.Fail("systemd-logind session unavailable: " + err.Error())
			}
			active, seat, err := parseLogindSessionProps(out)
			if err != nil {
				return registry.Fail("systemd-logind session probe failed: " + err.Error())
			}
			if !active {
				return registry.Fail("systemd-logind session is not active")
			}
			if seat == "" {
				return registry.NotApplicable("systemd-logind session has no seat")
			}
			return registry.OK(fmt.Sprintf("systemd-logind backlight device %s (%s)", name, seat))
		},
		New: func() (domain.Backlight, error) {
			return &logindBackend{
				r:             r,
				baseDir:       resolveBase(),
				defaultDevice: resolveDevice(),
			}, nil
		},
	}
}

func logindObject(r execx.Runner) busctl.Object {
	return busctl.System(r, logindService, logindSession, logindInterface)
}

type logindBackend struct {
	r             execx.Runner
	baseDir       string
	defaultDevice string
}

func parseLogindSessionProps(out string) (bool, string, error) {
	var lines []string
	for raw := range strings.SplitSeq(out, "\n") {
		if s := strings.TrimSpace(raw); s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) < 2 {
		return false, "", fmt.Errorf("unexpected busctl output %q", strings.TrimSpace(out))
	}

	var active bool
	switch lines[0] {
	case "b true":
		active = true
	case "b false":
		active = false
	default:
		return false, "", fmt.Errorf("unexpected Active property %q", lines[0])
	}

	if !strings.HasPrefix(lines[1], "(so)") {
		return false, "", fmt.Errorf("unexpected Seat property %q", lines[1])
	}
	rest := strings.TrimSpace(strings.TrimPrefix(lines[1], "(so)"))
	start := strings.IndexByte(rest, '"')
	if start < 0 {
		return false, "", fmt.Errorf("unexpected Seat property %q", lines[1])
	}
	end := strings.IndexByte(rest[start+1:], '"')
	if end < 0 {
		return false, "", fmt.Errorf("unexpected Seat property %q", lines[1])
	}
	seat := rest[start+1 : start+1+end]
	return active, seat, nil
}

func (b *logindBackend) GetBrightness() (domain.BrightnessState, error) {
	st, _, err := readSysfsBrightness(b.baseDir, b.defaultDevice, logindBackendName)
	return st, err
}

func (b *logindBackend) callSetBrightness(device string, target int) (domain.BrightnessState, error) {
	if err := logindObject(b.r).Call("SetBrightness", "ssu", "backlight", device, strconv.Itoa(target)); err != nil {
		return domain.BrightnessState{}, fmt.Errorf("systemd-logind SetBrightness failed: %w", err)
	}
	return b.GetBrightness()
}

func (b *logindBackend) SetBrightness(percent int) (domain.BrightnessState, error) {
	if err := validateBrightnessPercent(percent); err != nil {
		return domain.BrightnessState{}, err
	}
	st, _, err := readSysfsBrightness(b.baseDir, b.defaultDevice, logindBackendName)
	if err != nil {
		return st, err
	}
	target, err := ComputeAbsoluteBrightness(percent, st.Max)
	if err != nil {
		return st, err
	}
	return b.callSetBrightness(st.Device, target)
}

func (b *logindBackend) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	st, _, err := readSysfsBrightness(b.baseDir, b.defaultDevice, logindBackendName)
	if err != nil {
		return st, err
	}
	target, err := ComputeAdjustedBrightness(delta, st.Raw, st.Max)
	if err != nil {
		return st, err
	}
	return b.callSetBrightness(st.Device, target)
}
