package display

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

var _ domain.Backlight = (*sysfsBacklightBackend)(nil)

// SysfsBacklightFactory returns the registry factory for Linux sysfs backlight control.
func SysfsBacklightFactory(defaultDevice string) registry.Factory[domain.Backlight] {
	return SysfsBacklightFactoryWithBase(defaultBacklightBase, defaultDevice)
}

// SysfsBacklightFactoryWithBase returns the sysfs backlight factory reading from baseDir.
// It has no dependency on DISPLAY or xrandr so it works under X11, Wayland, and TTY sessions.
func SysfsBacklightFactoryWithBase(baseDir, defaultDevice string) registry.Factory[domain.Backlight] {
	if baseDir == "" {
		baseDir = defaultBacklightBase
	}
	return registry.Factory[domain.Backlight]{
		Name:     "sysfs",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			_, name, err := resolveBacklightDir(baseDir, defaultDevice)
			if err != nil {
				return registry.Fail(err.Error())
			}
			return registry.OK(fmt.Sprintf("sysfs backlight device %s", name))
		},
		New: func() (domain.Backlight, error) {
			return &sysfsBacklightBackend{
				baseDir:       baseDir,
				defaultDevice: defaultDevice,
			}, nil
		},
	}
}

type sysfsBacklightBackend struct {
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

func (b *sysfsBacklightBackend) GetBrightness() (domain.BrightnessState, error) {
	dir, name, err := resolveBacklightDir(b.baseDir, b.defaultDevice)
	if err != nil {
		return domain.BrightnessState{}, err
	}
	cur, err := readSysfsInt(filepath.Join(dir, "brightness"))
	if err != nil {
		return domain.BrightnessState{}, err
	}
	max, err := readSysfsInt(filepath.Join(dir, "max_brightness"))
	if err != nil {
		return domain.BrightnessState{}, err
	}
	pct := 0
	if max > 0 {
		pct = int(math.Round(float64(cur) * 100 / float64(max)))
	}
	return domain.BrightnessState{Device: name, Percent: pct, Raw: cur, Max: max}, nil
}

// ComputeBrightness computes the target raw brightness from a spec like "60%", "+10%", or "-10%".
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

func (b *sysfsBacklightBackend) SetBrightness(spec string) (domain.BrightnessState, error) {
	st, err := b.GetBrightness()
	if err != nil {
		return st, err
	}
	target, err := ComputeBrightness(spec, st.Raw, st.Max)
	if err != nil {
		return st, err
	}
	dir := filepath.Join(b.baseDir, st.Device)
	path := filepath.Join(dir, "brightness")
	if err := os.WriteFile(path, []byte(strconv.Itoa(target)), 0o644); err != nil {
		return st, fmt.Errorf("cannot write %s (%w); install brightnessctl or add a udev rule for backlight write access", path, err)
	}
	return b.GetBrightness()
}
