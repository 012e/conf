package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// MinBrightnessPercent is the minimum supported brightness percentage to avoid turning off the backlight.
	MinBrightnessPercent = 1
	// MaxBrightnessPercent is the maximum supported brightness percentage.
	MaxBrightnessPercent = 100
)

// BrightnessState reports backlight level in percent and raw units.
type BrightnessState struct {
	Backend string `json:"backend,omitempty"`
	Device  string `json:"device"`
	Percent int    `json:"percent"`
	Raw     int    `json:"raw"`
	Max     int    `json:"max"`
}

// Backlight controls display brightness.
type Backlight interface {
	GetBrightness() (BrightnessState, error)
	SetBrightness(percent int) (BrightnessState, error)
	AdjustBrightness(delta int) (BrightnessState, error)
}

// ParseBrightness parses an absolute brightness level such as "50", "50%", "50.5%",
// or a 0.0-1.0 ratio such as "0.5". Relative adjustments (+10%, -10%) are rejected.
func ParseBrightness(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty brightness value")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid brightness %q: relative adjustments are not supported by set (use 'display brightness up' or 'display brightness down')", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid brightness %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid brightness %q: must be non-negative", spec)
	}

	var pct int
	if !isPercent && strings.Contains(s, ".") {
		if val > 1.0 {
			return 0, fmt.Errorf("ambiguous decimal brightness %q (use %s%% for percent or 0.0-1.0 for ratio)", spec, s)
		}
		pct = int(math.Round(val * 100))
	} else {
		pct = int(math.Round(val))
	}

	if pct < MinBrightnessPercent {
		return 0, fmt.Errorf("brightness %d%% is below min %d%%", pct, MinBrightnessPercent)
	}
	if pct > MaxBrightnessPercent {
		return 0, fmt.Errorf("brightness %d%% exceeds max %d%%", pct, MaxBrightnessPercent)
	}
	return pct, nil
}

// ParseBrightnessStep parses an unsigned percentage step for brightness up/down (e.g. "5", "5%", "0.5%").
func ParseBrightnessStep(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty brightness step")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid brightness step %q: must be an unsigned percentage (e.g. 5 or 5%%)", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid brightness step %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid brightness step %q: must be positive", spec)
	}
	if !isPercent && strings.Contains(s, ".") {
		return 0, fmt.Errorf("ambiguous decimal brightness step %q (use %s%% for percent)", spec, s)
	}

	pct := int(math.Round(val))
	if pct <= 0 {
		return 0, fmt.Errorf("invalid brightness step %q: must be greater than 0", spec)
	}
	if pct > MaxBrightnessPercent {
		return 0, fmt.Errorf("brightness step %d%% exceeds max %d%%", pct, MaxBrightnessPercent)
	}
	return pct, nil
}
