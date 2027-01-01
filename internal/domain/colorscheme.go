package domain

import (
	"fmt"
	"strings"
)

// ColorSchemePreference is the user's preferred light or dark appearance. Apps decide whether to follow it.
type ColorSchemePreference string

// Supported color scheme preferences.
const (
	ColorSchemeDefault ColorSchemePreference = "default"
	ColorSchemeDark    ColorSchemePreference = "dark"
	ColorSchemeLight   ColorSchemePreference = "light"
)

// ParseColorScheme parses a color scheme preference, ignoring case.
func ParseColorScheme(raw string) (ColorSchemePreference, error) {
	switch p := ColorSchemePreference(strings.ToLower(strings.TrimSpace(raw))); p {
	case ColorSchemeDefault, ColorSchemeDark, ColorSchemeLight:
		return p, nil
	}
	return "", fmt.Errorf("invalid argument: unknown color scheme %q (valid: dark, light, default)", raw)
}

// ColorSchemeState reports the preferred color scheme.
type ColorSchemeState struct {
	Backend string                `json:"backend,omitempty"`
	Scheme  ColorSchemePreference `json:"scheme"`
	// Portal is the value apps see through the desktop portal, or empty when it is unavailable.
	Portal   ColorSchemePreference `json:"portal,omitempty"`
	Warnings []string              `json:"warnings,omitempty"`
}

// ColorScheme controls the preferred color scheme.
type ColorScheme interface {
	GetColorScheme() (ColorSchemeState, error)
	SetColorScheme(pref ColorSchemePreference) (ColorSchemeState, error)
}
