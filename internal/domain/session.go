package domain

import (
	"fmt"
	"strings"
	"time"
)

// SessionState reports screen sleep and screensaver state.
type SessionState struct {
	Backend        string `json:"backend,omitempty"`
	Enabled        bool   `json:"enabled"`
	Monitor        string `json:"monitor,omitempty"`
	StandbySec     int    `json:"standby_sec"`
	SuspendSec     int    `json:"suspend_sec"`
	OffSec         int    `json:"off_sec"`
	ScreenSaver    bool   `json:"screensaver_enabled"`
	ScreenSaverSec int    `json:"screensaver_sec"`
}

// SleepTimeouts holds optional screen sleep timeout updates in seconds.
// A nil field leaves the current value unchanged; 0 disables that stage.
type SleepTimeouts struct {
	StandbySec *int
	SuspendSec *int
	OffSec     *int
}

// ValidateSleepTimeouts checks that DPMS timeouts are non-negative and satisfy
// Xorg's monotonic ordering (standby <= suspend <= off) across non-zero stages.
func ValidateSleepTimeouts(standby, suspend, off int) error {
	for _, field := range []struct {
		name string
		val  int
	}{
		{"standby", standby},
		{"suspend", suspend},
		{string(SwitchOff), off},
	} {
		if field.val < 0 {
			return fmt.Errorf("invalid argument: %s timeout must be non-negative (got %d)", field.name, field.val)
		}
	}

	if standby > 0 && suspend > 0 && standby > suspend {
		return fmt.Errorf(
			"invalid argument: standby timeout (%s) must be <= suspend timeout (%s); lower or disable --standby or raise --suspend",
			formatTimeout(standby), formatTimeout(suspend),
		)
	}
	if suspend > 0 && off > 0 && suspend > off {
		return fmt.Errorf(
			"invalid argument: suspend timeout (%s) must be <= off timeout (%s); lower or disable --suspend",
			formatTimeout(suspend), formatTimeout(off),
		)
	}
	if standby > 0 && off > 0 && standby > off {
		return fmt.Errorf(
			"invalid argument: standby timeout (%s) must be <= off timeout (%s); lower or disable --standby",
			formatTimeout(standby), formatTimeout(off),
		)
	}
	return nil
}

func formatTimeout(sec int) string {
	if sec == 0 {
		return "0s"
	}
	s := (time.Duration(sec) * time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// Session controls automatic screen sleep and screensaver settings.
type Session interface {
	Status() (SessionState, error)
	SetSleep(mode string) (SessionState, error)
	SetSleepTimeouts(timeouts SleepTimeouts) (SessionState, error)
	SetScreenSaver(mode string) (SessionState, error)
	SetScreenSaverTimeout(sec int) (SessionState, error)
}
