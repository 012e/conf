package domain

import (
	"fmt"
	"strings"
)

// BackgroundMode controls how a wallpaper image is scaled or positioned on screen.
type BackgroundMode string

// Supported background scaling/positioning modes.
const (
	BackgroundModeFill    BackgroundMode = "fill"
	BackgroundModeFit     BackgroundMode = "fit"
	BackgroundModeStretch BackgroundMode = "stretch"
	BackgroundModeCenter  BackgroundMode = "center"
	BackgroundModeTile    BackgroundMode = "tile"
	BackgroundModeSpan    BackgroundMode = "span"
)

var validBackgroundModes = []BackgroundMode{
	BackgroundModeFill,
	BackgroundModeFit,
	BackgroundModeStretch,
	BackgroundModeCenter,
	BackgroundModeTile,
	BackgroundModeSpan,
}

// ValidBackgroundModes returns a copy of the supported background modes.
func ValidBackgroundModes() []BackgroundMode {
	out := make([]BackgroundMode, len(validBackgroundModes))
	copy(out, validBackgroundModes)
	return out
}

// ParseBackgroundMode parses a background scaling mode (case-insensitive).
func ParseBackgroundMode(raw string) (BackgroundMode, error) {
	switch BackgroundMode(strings.ToLower(strings.TrimSpace(raw))) {
	case BackgroundModeFill:
		return BackgroundModeFill, nil
	case BackgroundModeFit:
		return BackgroundModeFit, nil
	case BackgroundModeStretch:
		return BackgroundModeStretch, nil
	case BackgroundModeCenter:
		return BackgroundModeCenter, nil
	case BackgroundModeTile:
		return BackgroundModeTile, nil
	case BackgroundModeSpan:
		return BackgroundModeSpan, nil
	default:
		return "", fmt.Errorf("invalid argument: unknown background mode %q (valid: fill, fit, stretch, center, tile, span)", raw)
	}
}

// NormalizeHexColor validates and normalizes #RGB, RGB, #RRGGBB, or RRGGBB to lowercase #rrggbb.
func NormalizeHexColor(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if len(s) != 3 && len(s) != 6 {
		return "", fmt.Errorf("invalid argument: invalid hex color %q (expected #RRGGBB or #RGB)", raw)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return "", fmt.Errorf("invalid argument: invalid hex color %q (expected #RRGGBB or #RGB)", raw)
		}
	}
	s = strings.ToLower(s)
	if len(s) == 3 {
		return fmt.Sprintf("#%c%c%c%c%c%c", s[0], s[0], s[1], s[1], s[2], s[2]), nil
	}
	return "#" + s, nil
}

// BackgroundEntry describes the wallpaper or solid color applied to an output (or all outputs when Output is empty).
type BackgroundEntry struct {
	Output string         `json:"output,omitempty"`
	Path   string         `json:"path,omitempty"`
	Color  string         `json:"color,omitempty"`
	Mode   BackgroundMode `json:"mode,omitempty"`
}

// BackgroundState describes the current desktop background configuration.
type BackgroundState struct {
	Backend string            `json:"backend,omitempty"`
	Entries []BackgroundEntry `json:"entries"`
	Source  string            `json:"source,omitempty"`
}

// BackgroundSetOptions configures a background update.
type BackgroundSetOptions struct {
	Path   string
	Color  string
	Mode   BackgroundMode
	Output string
	Save   bool
}

// Background controls desktop wallpaper and solid background color.
type Background interface {
	GetBackground() (BackgroundState, error)
	SetBackground(opts BackgroundSetOptions) (BackgroundState, error)
}

// BackgroundRestorer is an optional capability for backends that can re-apply a persisted background.
type BackgroundRestorer interface {
	RestoreBackground() (BackgroundState, error)
}
