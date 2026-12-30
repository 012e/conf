package domain

import (
	"fmt"
	"slices"
	"strings"
)

// SwitchMode represents a normalized boolean toggle action.
type SwitchMode string

const (
	SwitchOn     SwitchMode = "on"
	SwitchOff    SwitchMode = "off"
	SwitchToggle SwitchMode = "toggle"
)

// ParseSwitchMode normalizes common boolean switch inputs ("on", "off", "toggle", etc.)
// to SwitchOn, SwitchOff, or SwitchToggle.
func ParseSwitchMode(raw, label string) (SwitchMode, error) {
	return ParseSwitchModeWith(raw, label, nil, nil)
}

// ParseSwitchModeWith normalizes boolean switch inputs using the standard set plus optional
// domain-specific aliases for on and off states (e.g. "mute"/"unmute" or "pause"/"resume").
func ParseSwitchModeWith(raw, label string, onAliases, offAliases []string) (SwitchMode, error) {
	if label == "" {
		label = "switch"
	}
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "toggle":
		return SwitchToggle, nil
	case "on", "enable", "enabled", "true", "1":
		return SwitchOn, nil
	case string(SwitchOff), "disable", "disabled", "false", "0":
		return SwitchOff, nil
	}
	if slices.Contains(onAliases, v) {
		return SwitchOn, nil
	}
	if slices.Contains(offAliases, v) {
		return SwitchOff, nil
	}
	return "", fmt.Errorf("invalid %s mode %q (expected on, off, or toggle)", label, raw)
}
