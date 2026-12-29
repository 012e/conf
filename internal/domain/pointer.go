package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// MinPointerSpeedPercent is the minimum supported pointer speed percentage.
	MinPointerSpeedPercent = 0
	// MaxPointerSpeedPercent is the maximum supported pointer speed percentage.
	MaxPointerSpeedPercent = 100
)

// PointerSetting identifies a portable boolean pointer/touchpad setting.
type PointerSetting string

const (
	// PointerSettingAccel controls pointer acceleration.
	PointerSettingAccel PointerSetting = "accel"
	// PointerSettingNaturalScroll controls natural (inverted) scrolling.
	PointerSettingNaturalScroll PointerSetting = "natural-scroll"
	// PointerSettingLeftHanded controls left-handed primary/secondary button swap.
	PointerSettingLeftHanded PointerSetting = "left-handed"
	// PointerSettingTouchpad controls whether the touchpad is enabled.
	PointerSettingTouchpad PointerSetting = "touchpad"
	// PointerSettingTap controls tap-to-click on touchpads.
	PointerSettingTap PointerSetting = "tap"
)

// PointerDevice describes a pointer or touchpad device.
type PointerDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Role    string `json:"role,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// PointerSpeedState reports the current pointer speed on a normalized 0-100% scale.
type PointerSpeedState struct {
	Backend string         `json:"backend,omitempty"`
	Device  *PointerDevice `json:"device,omitempty"`
	Percent int            `json:"percent"`
}

// PointerBoolState reports the state of a portable boolean pointer setting.
type PointerBoolState struct {
	Backend string         `json:"backend,omitempty"`
	Device  *PointerDevice `json:"device,omitempty"`
	Setting PointerSetting `json:"setting"`
	Enabled bool           `json:"enabled"`
}

// PointerOption describes a low-level, backend-specific option on a pointer device.
type PointerOption struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Pointer is the core cross-platform interface for pointer and touchpad settings.
type Pointer interface {
	GetPointerSpeed(device string) (PointerSpeedState, error)
	SetPointerSpeed(device string, percent int) (PointerSpeedState, error)
	AdjustPointerSpeed(device string, delta int) (PointerSpeedState, error)
	GetPointerBool(device string, setting PointerSetting) (PointerBoolState, error)
	SetPointerBool(device string, setting PointerSetting, mode SwitchMode) (PointerBoolState, error)
}

// PointerDeviceLister is an optional capability for backends that can enumerate pointer devices.
type PointerDeviceLister interface {
	ListDevices() ([]PointerDevice, error)
}

// PointerOptions is an optional low-level escape hatch for backend-specific device options.
type PointerOptions interface {
	ListOptions(device string) (PointerDevice, []PointerOption, error)
	GetOption(device, name string) (PointerDevice, PointerOption, error)
	SetOption(device, name, value string) (PointerDevice, PointerOption, error)
	ToggleOption(device, name string) (PointerDevice, PointerOption, error)
}

// ClampPointerSpeed clamps percent to [MinPointerSpeedPercent, MaxPointerSpeedPercent].
func ClampPointerSpeed(percent int) int {
	if percent < MinPointerSpeedPercent {
		return MinPointerSpeedPercent
	}
	if percent > MaxPointerSpeedPercent {
		return MaxPointerSpeedPercent
	}
	return percent
}

// ParsePointerSpeed parses an absolute pointer speed such as "50", "50%", "50.5%",
// or a 0.0-1.0 ratio such as "0.5". Relative adjustments (+10%, -10%) are rejected.
func ParsePointerSpeed(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty pointer speed value")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid pointer speed %q: relative adjustments are not supported by set (use 'pointer speed up' or 'pointer speed down')", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid pointer speed %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid pointer speed %q: must be non-negative", spec)
	}

	var pct int
	if !isPercent && strings.Contains(s, ".") {
		if val > 1.0 {
			return 0, fmt.Errorf("ambiguous decimal pointer speed %q (use %s%% for percent or 0.0-1.0 for ratio)", spec, s)
		}
		pct = int(math.Round(val * 100))
	} else {
		pct = int(math.Round(val))
	}

	if pct < MinPointerSpeedPercent {
		return 0, fmt.Errorf("invalid pointer speed %d%%: is below min %d%%", pct, MinPointerSpeedPercent)
	}
	if pct > MaxPointerSpeedPercent {
		return 0, fmt.Errorf("invalid pointer speed %d%%: exceeds max %d%%", pct, MaxPointerSpeedPercent)
	}
	return pct, nil
}

// ParsePointerSpeedStep parses an unsigned percentage step for speed up/down (e.g. "10", "10%", "5.5%").
func ParsePointerSpeedStep(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty pointer speed step")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid pointer speed step %q: must be an unsigned percentage (e.g. 10 or 10%%)", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid pointer speed step %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid pointer speed step %q: must be positive", spec)
	}
	if !isPercent && strings.Contains(s, ".") {
		return 0, fmt.Errorf("ambiguous decimal pointer speed step %q (use %s%% for percent)", spec, s)
	}

	pct := int(math.Round(val))
	if pct <= 0 {
		return 0, fmt.Errorf("invalid pointer speed step %q: must be greater than 0", spec)
	}
	if pct > MaxPointerSpeedPercent {
		return 0, fmt.Errorf("invalid pointer speed step %d%%: exceeds max %d%%", pct, MaxPointerSpeedPercent)
	}
	return pct, nil
}
