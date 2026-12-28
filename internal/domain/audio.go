package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// MaxVolumePercent is the maximum supported audio volume percentage.
const MaxVolumePercent = 150

// AudioDevice represents a playback sink or capture source.
type AudioDevice struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Volume      int    `json:"volume"`
	Muted       bool   `json:"muted"`
	Default     bool   `json:"default"`
}

// AudioStatus summarizes the default output and input state.
type AudioStatus struct {
	Backend  string       `json:"backend"`
	Sink     *AudioDevice `json:"sink,omitempty"`
	Source   *AudioDevice `json:"source,omitempty"`
	Volume   int          `json:"volume"`
	Muted    bool         `json:"muted"`
	Warnings []string     `json:"warnings,omitempty"`
}

// Audio controls system volume, mute state, and listing playback sinks.
type Audio interface {
	Status() (AudioStatus, error)
	SetVolume(percent int) (int, error)
	AdjustVolume(delta int) (int, error)
	SetMute(mode string) (bool, error)
	ListSinks() ([]AudioDevice, error)
}

// AudioSwitcher manages capture sources and default sink/source selection.
type AudioSwitcher interface {
	ListSources() ([]AudioDevice, error)
	SetDefaultSink(query string) (AudioDevice, error)
	SetDefaultSource(query string) (AudioDevice, error)
}

// ParseVolume parses an absolute volume level such as "50", "50%", "50.5%",
// or a 0.0-1.5 ratio such as "0.5". Relative adjustments (+5%, -5%) are rejected.
func ParseVolume(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty volume value")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid volume %q: relative adjustments are not supported by set (use 'audio volume up' or 'audio volume down')", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid volume %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid volume %q: must be non-negative", spec)
	}

	var pct int
	if !isPercent && strings.Contains(s, ".") {
		if val > 1.5 {
			return 0, fmt.Errorf("ambiguous decimal volume %q (use %s%% for percent or 0.0-1.5 for ratio)", spec, s)
		}
		pct = int(math.Round(val * 100))
	} else {
		pct = int(math.Round(val))
	}

	if pct > MaxVolumePercent {
		return 0, fmt.Errorf("volume %d%% exceeds max %d%%", pct, MaxVolumePercent)
	}
	return pct, nil
}

// ParseVolumeStep parses an unsigned percentage step for volume up/down (e.g. "5", "5%", "0.5%").
func ParseVolumeStep(spec string) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty volume step")
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("invalid volume step %q: must be an unsigned percentage (e.g. 5 or 5%%)", spec)
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid volume step %q", spec)
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid volume step %q: must be positive", spec)
	}
	if !isPercent && strings.Contains(s, ".") {
		return 0, fmt.Errorf("ambiguous decimal volume step %q (use %s%% for percent)", spec, s)
	}

	pct := int(math.Round(val))
	if pct <= 0 {
		return 0, fmt.Errorf("invalid volume step %q: must be greater than 0", spec)
	}
	if pct > MaxVolumePercent {
		return 0, fmt.Errorf("volume step %d%% exceeds max %d%%", pct, MaxVolumePercent)
	}
	return pct, nil
}
