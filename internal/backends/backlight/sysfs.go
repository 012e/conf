package backlight

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/registry"
)

const sysfsBackendName = "sysfs"

var _ domain.Backlight = (*sysfsBackend)(nil)

// SysfsFactory returns the registry factory for Linux sysfs backlight control.
func SysfsFactory(defaultDevice string) registry.Factory[domain.Backlight] {
	return SysfsFactoryWithBase(useDefaultBacklightBase, defaultDevice)
}

// SysfsFactoryFunc returns the registry factory for Linux sysfs backlight control,
// resolving the default device name lazily via defaultDeviceFn on each Probe/New call.
func SysfsFactoryFunc(defaultDeviceFn func() string) registry.Factory[domain.Backlight] {
	return SysfsFactoryWithBaseFunc(useDefaultBacklightBase, defaultDeviceFn)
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
		Name:     sysfsBackendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			_, name, err := resolveBacklightDir(resolveBase(), resolveDevice())
			if err != nil {
				return backlightProbeFailure(err)
			}
			return registry.OK(fmt.Sprintf("sysfs backlight device %s", name))
		},
		New: func() (domain.Backlight, error) {
			return &sysfsBackend{
				baseDir:       resolveBase(),
				defaultDevice: resolveDevice(),
			}, nil
		},
	}
}

type sysfsBackend struct {
	baseDir       string
	defaultDevice string
}

var errNoBacklightDevices = errors.New("no backlight devices found")

// backlightProbeFailure marks absent hardware as not applicable.
func backlightProbeFailure(err error) registry.ProbeResult {
	if errors.Is(err, errNoBacklightDevices) || errors.Is(err, fs.ErrNotExist) {
		return registry.NotApplicable(err.Error())
	}
	return registry.Fail(err.Error())
}

func resolveBacklightDir(baseDir, defaultDevice string) (string, string, error) {
	if baseDir == "" {
		baseDir = DefaultBacklightBase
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
		return "", "", fmt.Errorf("%w under %s", errNoBacklightDevices, baseDir)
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
	maxRaw, err := readSysfsInt(filepath.Join(dir, "max_brightness"))
	if err != nil {
		return domain.BrightnessState{}, "", err
	}
	pct := 0
	if maxRaw > 0 {
		pct = int(math.Round(float64(cur) * 100 / float64(maxRaw)))
	}
	return domain.BrightnessState{Backend: backendName, Device: name, Percent: pct, Raw: cur, Max: maxRaw}, dir, nil
}

func (b *sysfsBackend) GetBrightness() (domain.BrightnessState, error) {
	st, _, err := readSysfsBrightness(b.baseDir, b.defaultDevice, sysfsBackendName)
	return st, err
}

func validateBrightnessPercent(percent int) error {
	if percent < domain.MinBrightnessPercent {
		return fmt.Errorf("brightness %d%% is below min %d%%", percent, domain.MinBrightnessPercent)
	}
	if percent > domain.MaxBrightnessPercent {
		return fmt.Errorf("brightness %d%% exceeds max %d%%", percent, domain.MaxBrightnessPercent)
	}
	return nil
}

func clampRawBrightness(pct float64, maxRaw int) int {
	raw := int(math.Round(pct * float64(maxRaw) / 100))
	if raw < 1 {
		return 1
	}
	if raw > maxRaw {
		return maxRaw
	}
	return raw
}

// ComputeAbsoluteBrightness computes the target raw brightness for an absolute percentage (1-100).
// The raw value is clamped to [1, maxRaw] to avoid turning off the backlight.
func ComputeAbsoluteBrightness(percent, maxRaw int) (int, error) {
	if err := validateBrightnessPercent(percent); err != nil {
		return 0, err
	}
	if maxRaw <= 0 {
		return 0, fmt.Errorf("invalid max brightness %d", maxRaw)
	}
	return clampRawBrightness(float64(percent), maxRaw), nil
}

// ComputeAdjustedBrightness computes the target raw brightness by applying a relative percentage delta.
// The target percentage is clamped to [1, 100] (and the raw value to [1, maxRaw]).
func ComputeAdjustedBrightness(delta, cur, maxRaw int) (int, error) {
	if maxRaw <= 0 {
		return 0, fmt.Errorf("invalid max brightness %d", maxRaw)
	}
	curPct := float64(cur) * 100 / float64(maxRaw)
	targetPct := curPct + float64(delta)
	if targetPct < domain.MinBrightnessPercent {
		targetPct = domain.MinBrightnessPercent
	}
	if targetPct > domain.MaxBrightnessPercent {
		targetPct = domain.MaxBrightnessPercent
	}
	return clampRawBrightness(targetPct, maxRaw), nil
}

func (b *sysfsBackend) writeBrightness(dir string, target int) (domain.BrightnessState, error) {
	path := filepath.Join(dir, "brightness")
	if err := os.WriteFile(path, []byte(strconv.Itoa(target)), 0o644); err != nil {
		return domain.BrightnessState{}, fmt.Errorf("cannot write %s (%w); use the logind backend (requires systemd-logind + busctl), add a udev rule, or grant write permissions for backlight control", path, err)
	}
	return b.GetBrightness()
}

func (b *sysfsBackend) SetBrightness(percent int) (domain.BrightnessState, error) {
	if err := validateBrightnessPercent(percent); err != nil {
		return domain.BrightnessState{}, err
	}
	st, dir, err := readSysfsBrightness(b.baseDir, b.defaultDevice, sysfsBackendName)
	if err != nil {
		return st, err
	}
	target, err := ComputeAbsoluteBrightness(percent, st.Max)
	if err != nil {
		return st, err
	}
	return b.writeBrightness(dir, target)
}

func (b *sysfsBackend) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	st, dir, err := readSysfsBrightness(b.baseDir, b.defaultDevice, sysfsBackendName)
	if err != nil {
		return st, err
	}
	target, err := ComputeAdjustedBrightness(delta, st.Raw, st.Max)
	if err != nil {
		return st, err
	}
	return b.writeBrightness(dir, target)
}
