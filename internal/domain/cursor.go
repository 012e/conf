package domain

import "fmt"

// DefaultCursorSize is the default cursor size in pixels when none is configured.
const DefaultCursorSize = 24

// ValidateCursorSize checks that size is within the valid pixel range [1, 512].
func ValidateCursorSize(size int) error {
	if size <= 0 || size > 512 {
		return fmt.Errorf("invalid argument: invalid cursor size %d (must be between 1 and 512)", size)
	}
	return nil
}

// CursorTheme describes an installed cursor theme discovered from icon directories.
type CursorTheme struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Active      bool   `json:"active,omitempty"`
}

// CursorTarget describes cursor settings read from or written to a single configuration target.
type CursorTarget struct {
	Target string `json:"target"`
	Theme  string `json:"theme,omitempty"`
	Size   int    `json:"size,omitempty"`
	Path   string `json:"path,omitempty"`
}

// CursorState describes the current desktop cursor configuration across targets.
type CursorState struct {
	Backend    string         `json:"backend,omitempty"`
	Theme      string         `json:"theme"`
	Size       int            `json:"size"`
	Consistent bool           `json:"consistent"`
	Targets    []CursorTarget `json:"targets,omitempty"`
	Warnings   []string       `json:"warnings,omitempty"`
}

// CursorSetOptions configures a cursor theme and/or size update.
type CursorSetOptions struct {
	Theme  string
	Size   int
	DryRun bool
}

// Cursor controls the desktop cursor theme and size.
type Cursor interface {
	GetCursor() (CursorState, error)
	SetCursor(opts CursorSetOptions) (CursorState, error)
}

// CursorThemeCatalog is an optional capability for backends that enumerate installed cursor themes.
type CursorThemeCatalog interface {
	ListCursorThemes() ([]CursorTheme, error)
}
