package backlight

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/registry"
)

const defaultBacklightBase = "/sys/class/backlight"

var _ domain.Backlight = (*sysfsBackend)(nil)

// SysfsFactory returns the registry factory for Linux sysfs backlight control.
func SysfsFactory(defaultDevice string) registry.Factory[domain.Backlight] {
	return SysfsFactoryWithBase(defaultBacklightBase, defaultDevice)
}

// SysfsFactoryFunc returns the registry factory for Linux sysfs backlight control,
// resolving the default device name lazily via defaultDeviceFn on each Probe/New call.
func SysfsFactoryFunc(defaultDeviceFn func() string) registry.Factory[domain.Backlight] {
	return SysfsFactoryWithBaseFunc(defaultBacklightBase, defaultDeviceFn)
}

// SysfsFactoryWithBase returns the sysfs backlight factory reading from baseDir.
// It has no dependency on DISPLAY or xrandr so it works under X11, Wayland, and TTY sessions.
func SysfsFactoryWithBase(baseDir, defaultDevice string) registry.Factory[domain.Backlight] {
	return SysfsFactoryWithBaseFunc(baseDir, func() string { return defaultDevice })
}

// SysfsFactoryWithBaseFunc returns the sysfs backlight factory reading from baseDir,
// resolving the default device name lazily via defaultDeviceFn on each Probe/New call.
// It has no dependency on DISPLAY or xrandr so it works under X11, Wayland, and TTY sessions.
func SysfsFactoryWithBaseFunc(baseDir string, defaultDeviceFn func() string) registry.Factory[domain.Backlight] {
	if baseDir == "" {
		baseDir = defaultBacklightBase
	}
	resolveDevice := func() string {
		if defaultDeviceFn == nil {
			return ""
		}
		return defaultDeviceFn()
	}
	return registry.Factory[domain.Backlight]{
		Name:     "sysfs",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			_, name, err := resolveBacklightDir(baseDir, resolveDevice())
			if err != nil {
				return registry.Fail(err.Error())
			}
			return registry.OK(fmt.Sprintf("sysfs backlight device %s", name))
		},
		New: func() (domain.Backlight, error) {
			return &sysfsBackend{
				baseDir:       baseDir,
				defaultDevice: resolveDevice(),
			}, nil
		},
	}
}

type sysfsBackend struct {
	baseDir       string
	defaultDevice string
}

func resolveBacklightDir(baseDir, defaultDevice string) (string, string, error) {
	if baseDir == "" {
		baseDir = defaultBacklightBase
	}
	if defaultDevice != "" {
		dir := filepath.Join(baseDir, defaultDevice)
		if _, err := os.Stat(dir); err == nil {
			return dir, defaultDevice, nil
		}
		return "", "", fmt.Errorf("backlight device %q not found under %s", defaultDevice, baseDir)
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return "", "", fmt.Errorf("no backlight sysfs available: %w", err)
	}
	if len(entries) == 0 {
		return "", "", fmt.Errorf("no backlight devices found under %s", baseDir)
	}
	name := entries[0].Name()
	return filepath.Join(baseDir, name), name, nil
}

func readSysfsInt(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func readSysfsBrightness(baseDir, defaultDevice, backendName string) (domain.BrightnessState, string, error) {
	dir, name, err := resolveBacklightDir(baseDir, defaultDevice)
	if err != nil {
		return domain.BrightnessState{}, "", err
	}
	cur, err := readSysfsInt(filepath.Join(dir, "brightness"))
	if err != nil {
		return domain.BrightnessState{}, "", err
	}
	max, err := readSysfsInt(filepath.Join(dir, "max_brightness"))
	if err != nil {
		return domain.BrightnessState{}, "", err
	}
	pct := 0
	if max > 0 {
		pct = int(math.Round(float64(cur) * 100 / float64(max)))
	}
	return domain.BrightnessState{Backend: backendName, Device: name, Percent: pct, Raw: cur, Max: max}, dir, nil
}

func (b *sysfsBackend) GetBrightness() (domain.BrightnessState, error) {
	st, _, err := readSysfsBrightness(b.baseDir, b.defaultDevice, "sysfs")
	return st, err
}

// ComputeBrightness computes the target raw brightness from a spec like "60%", "+10%", or "-10%".
// The target percentage is clamped to 1-100% (and the raw value to [1, max]) to avoid turning off the backlight.
func ComputeBrightness(spec string, cur, max int) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" || max <= 0 {
		return 0, fmt.Errorf("invalid brightness spec %q", spec)
	}
	relative := false
	sign := 1
	if strings.HasPrefix(s, "+") {
		relative = true
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		relative = true
		sign = -1
		s = s[1:]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), "%")
	pct, err := strconv.ParseFloat(s, 64)
	if err != nil || pct < 0 {
		return 0, fmt.Errorf("invalid brightness spec %q", spec)
	}
	curPct := float64(cur) * 100 / float64(max)
	targetPct := pct
	if relative {
		targetPct = curPct + float64(sign)*pct
	}
	if targetPct < 1 {
		targetPct = 1
	}
	if targetPct > 100 {
		targetPct = 100
	}
	raw := int(math.Round(targetPct * float64(max) / 100))
	if raw < 1 {
		raw = 1
	}
	if raw > max {
		raw = max
	}
	return raw, nil
}

func (b *sysfsBackend) SetBrightness(spec string) (domain.BrightnessState, error) {
	st, dir, err := readSysfsBrightness(b.baseDir, b.defaultDevice, "sysfs")
	if err != nil {
		return st, err
	}
	target, err := ComputeBrightness(spec, st.Raw, st.Max)
	if err != nil {
		return st, err
	}
	path := filepath.Join(dir, "brightness")
	if err := os.WriteFile(path, []byte(strconv.Itoa(target)), 0o644); err != nil {
		return st, fmt.Errorf("cannot write %s (%w); use the logind backend (requires systemd-logind + busctl), add a udev rule, or grant write permissions for backlight control", path, err)
	}
	return b.GetBrightness()
}
