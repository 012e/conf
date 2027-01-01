package domain

// SessionState reports screensaver state.
type SessionState struct {
	Backend        string `json:"backend,omitempty"`
	ScreenSaver    bool   `json:"screensaver_enabled"`
	ScreenSaverSec int    `json:"screensaver_sec"`
	// Warnings are limits of the change that the user should know about.
	Warnings []string `json:"warnings,omitempty"`
}

// Session controls screensaver settings.
type Session interface {
	Status() (SessionState, error)
	SetScreenSaver(mode string) (SessionState, error)
	SetScreenSaverTimeout(sec int) (SessionState, error)
}
