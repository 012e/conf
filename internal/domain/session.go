package domain

// SessionState reports screen sleep and screensaver state.
type SessionState struct {
	Backend     string `json:"backend,omitempty"`
	Enabled     bool   `json:"enabled"`
	Monitor     string `json:"monitor,omitempty"`
	StandbySec  int    `json:"standby_sec"`
	SuspendSec  int    `json:"suspend_sec"`
	OffSec      int    `json:"off_sec"`
	ScreenSaver bool   `json:"screensaver_enabled"`
}

// Session controls automatic screen sleep and screensaver settings.
type Session interface {
	Status() (SessionState, error)
	SetSleep(mode string) (SessionState, error)
	SetScreenSaver(mode string) (SessionState, error)
}
