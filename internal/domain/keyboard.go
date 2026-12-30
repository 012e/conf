package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// CapsLockMode represents a portable Caps Lock remapping behavior.
type CapsLockMode string

const (
	// CapsLockDefault leaves Caps Lock with its standard behavior.
	CapsLockDefault CapsLockMode = "default"
	// CapsLockEscape maps Caps Lock to Escape.
	CapsLockEscape CapsLockMode = "escape"
	// CapsLockSwapEscape swaps Caps Lock and Escape.
	CapsLockSwapEscape CapsLockMode = "swap-escape"
	// CapsLockCtrl maps Caps Lock to Control.
	CapsLockCtrl CapsLockMode = "ctrl"
	// CapsLockSwapCtrl swaps Caps Lock and Control.
	CapsLockSwapCtrl CapsLockMode = "swap-ctrl"
	// CapsLockDisabled disables Caps Lock.
	CapsLockDisabled CapsLockMode = "disabled"
)

var validCapsLockModes = []CapsLockMode{
	CapsLockDefault,
	CapsLockEscape,
	CapsLockSwapEscape,
	CapsLockCtrl,
	CapsLockSwapCtrl,
	CapsLockDisabled,
}

// ValidCapsLockModes returns a copy of the canonical Caps Lock modes.
func ValidCapsLockModes() []CapsLockMode {
	out := make([]CapsLockMode, len(validCapsLockModes))
	copy(out, validCapsLockModes)
	return out
}

// ParseCapsLockMode parses a Caps Lock mode (case-insensitive) including friendly aliases.
func ParseCapsLockMode(raw string) (CapsLockMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "default", "normal":
		return CapsLockDefault, nil
	case "escape", "esc":
		return CapsLockEscape, nil
	case "swap-escape", "swap-esc":
		return CapsLockSwapEscape, nil
	case "ctrl", "control":
		return CapsLockCtrl, nil
	case "swap-ctrl", "swap-control":
		return CapsLockSwapCtrl, nil
	case "disabled", string(SwitchOff), "none":
		return CapsLockDisabled, nil
	default:
		return "", fmt.Errorf("invalid capslock mode %q (valid: default, escape, swap-escape, ctrl, swap-ctrl, disabled)", raw)
	}
}

// ParseRepeatDelayMs parses a positive auto-repeat delay in milliseconds (e.g. "200" or "200ms").
func ParseRepeatDelayMs(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(strings.ToLower(s), "ms") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("invalid repeat delay %q: must be a positive integer (ms)", raw)
	}
	return v, nil
}

// ParseRepeatRateHz parses a positive auto-repeat rate in Hz (e.g. "30", "30Hz", or "30hz").
func ParseRepeatRateHz(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(strings.ToLower(s), "hz") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("invalid repeat rate %q: must be a positive integer (Hz)", raw)
	}
	return v, nil
}

// KeyboardLayoutState describes the active keyboard layout and optional variant.
type KeyboardLayoutState struct {
	Backend string `json:"backend,omitempty"`
	Layout  string `json:"layout"`
	Variant string `json:"variant,omitempty"`
}

// KeyboardVariant describes a variant belonging to a keyboard layout.
type KeyboardVariant struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Active      bool   `json:"active,omitempty"`
}

// KeyboardLayout describes an available keyboard layout and its variants.
type KeyboardLayout struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Variants    []KeyboardVariant `json:"variants,omitempty"`
	Active      bool              `json:"active,omitempty"`
}

// KeyboardRepeatState describes keyboard auto-repeat settings.
type KeyboardRepeatState struct {
	Backend string `json:"backend,omitempty"`
	Enabled bool   `json:"enabled"`
	DelayMs int    `json:"delay_ms"`
	RateHz  int    `json:"rate_hz"`
}

// KeyboardCapsLockState describes the active Caps Lock remapping mode.
type KeyboardCapsLockState struct {
	Backend string       `json:"backend,omitempty"`
	Mode    CapsLockMode `json:"mode"`
}

// KeyboardOption describes an available or active backend-specific keyboard option.
type KeyboardOption struct {
	Name        string `json:"name"`
	Category    string `json:"category,omitempty"`
	Group       string `json:"group,omitempty"`
	Description string `json:"description,omitempty"`
	Exclusive   bool   `json:"exclusive,omitempty"`
	Active      bool   `json:"active,omitempty"`
}

// KeyboardOptionsState reports active backend-specific keyboard options.
type KeyboardOptionsState struct {
	Backend string           `json:"backend,omitempty"`
	Options []string         `json:"options"`
	Items   []KeyboardOption `json:"items"`
}

// Keyboard is the core cross-platform interface for keyboard layout control.
type Keyboard interface {
	GetLayout() (KeyboardLayoutState, error)
	SetLayout(layout, variant string) (KeyboardLayoutState, error)
}

// KeyboardLayoutCatalog is an optional capability for backends that can list
// available keyboard layouts and variants.
type KeyboardLayoutCatalog interface {
	ListKeyboardLayouts() ([]KeyboardLayout, error)
}

// KeyboardRepeat is an optional capability for backends that can read and
// configure keyboard auto-repeat enabled state, delay, and rate.
type KeyboardRepeat interface {
	GetKeyboardRepeat() (KeyboardRepeatState, error)
	SetKeyboardRepeat(delayMs, rateHz int) (KeyboardRepeatState, error)
	SetKeyboardRepeatEnabled(mode SwitchMode) (KeyboardRepeatState, error)
}

// KeyboardCapsLock is an optional capability for backends that can read and
// remap the Caps Lock key behavior.
type KeyboardCapsLock interface {
	GetCapsLock() (KeyboardCapsLockState, error)
	SetCapsLock(mode CapsLockMode) (KeyboardCapsLockState, error)
}

// KeyboardOptions is an optional capability for backends that expose low-level
// keyboard options (for example, XKB options on Linux).
type KeyboardOptions interface {
	GetKeyboardOptions() ([]string, error)
	SetKeyboardOptions(options []string) ([]string, error)
}

// KeyboardOptionCatalog is an optional capability for backends that can list
// available keyboard options with human-readable descriptions.
type KeyboardOptionCatalog interface {
	ListKeyboardOptions() ([]KeyboardOption, error)
}
