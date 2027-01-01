package domain

import (
	"errors"
	"fmt"
)

// IdleTimeouts reports how long the system stays idle before an action runs,
// per power source. A value of 0 means never.
type IdleTimeouts struct {
	Backend    string `json:"backend,omitempty"`
	ACSec      int    `json:"ac_sec"`
	BatterySec int    `json:"battery_sec"`
	// Warnings explain caveats, such as another idle daemon that may act as well.
	Warnings []string `json:"warnings,omitempty"`
}

// IdleTimeoutUpdate holds optional idle timeout changes in seconds.
// A nil field leaves the current value unchanged; 0 means never.
type IdleTimeoutUpdate struct {
	ACSec      *int
	BatterySec *int
}

// Validate checks that the update changes something and has no negative timeouts.
func (u IdleTimeoutUpdate) Validate() error {
	if u.ACSec == nil && u.BatterySec == nil {
		return errors.New("invalid argument: no idle timeout given")
	}
	for _, sec := range []*int{u.ACSec, u.BatterySec} {
		if sec != nil && *sec < 0 {
			return fmt.Errorf("invalid argument: idle timeout must be non-negative (got %d)", *sec)
		}
	}
	return nil
}

// Single returns the one timeout to apply on backends that cannot tell power sources apart.
func (u IdleTimeoutUpdate) Single(backend string) (int, error) {
	if err := u.Validate(); err != nil {
		return 0, err
	}
	if u.ACSec == nil || u.BatterySec == nil || *u.ACSec != *u.BatterySec {
		return 0, fmt.Errorf("invalid argument: %s uses the same timeout on AC and battery; set a single duration instead", backend)
	}
	return *u.ACSec, nil
}

// IdleTimer controls one idle action, such as turning the screen off or going to sleep.
// Each action has its own registry because different tools may own them.
type IdleTimer interface {
	Status() (IdleTimeouts, error)
	SetTimeouts(update IdleTimeoutUpdate) (IdleTimeouts, error)
}
