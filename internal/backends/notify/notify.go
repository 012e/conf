// Package notify implements domain.Notify for notification daemons and desktops.
package notify

import (
	"fmt"

	"conf/internal/domain"
)

// setPaused resolves mode against the current state, applies it and confirms that it took effect.
func setPaused(mode string, status func() (domain.NotifyStatus, error), write func(bool) error) (bool, error) {
	parsed, err := domain.ParseSwitchModeWith(mode, "pause", []string{"pause", "paused"}, []string{"resume", "unpause"})
	if err != nil {
		return false, err
	}
	want := parsed == domain.SwitchOn
	if parsed == domain.SwitchToggle {
		st, err := status()
		if err != nil {
			return false, err
		}
		want = !st.Paused
	}
	if err := write(want); err != nil {
		return false, err
	}
	st, err := status()
	if err != nil {
		return false, err
	}
	if st.Paused != want {
		state := "active"
		if st.Paused {
			state = "paused"
		}
		return st.Paused, fmt.Errorf("%s: notifications are still %s", st.Backend, state)
	}
	return st.Paused, nil
}
