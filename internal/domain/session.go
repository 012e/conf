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

// SleepTimeouts holds optional screen sleep timeout updates in seconds.
// A nil field leaves the current value unchanged; 0 disables that stage.
type SleepTimeouts struct {
	StandbySec *int
	SuspendSec *int
	OffSec     *int
}

// Session controls automatic screen sleep and screensaver settings.
type Session interface {
	Status() (SessionState, error)
	SetSleep(mode string) (SessionState, error)
	SetSleepTimeouts(timeouts SleepTimeouts) (SessionState, error)
	SetScreenSaver(mode string) (SessionState, error)
}
