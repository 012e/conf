package idle

import (
	"errors"
	"fmt"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/lxqtpower"
)

const lxqtName = "lxqt"

// LxqtScreenOffFactory returns the screen-off factory for LXQt power management.
func LxqtScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return LxqtScreenOffFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxqtScreenOffFactoryWithEnv is LxqtScreenOffFactory with custom environment and home lookups.
func LxqtScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.IdleTimer] {
	return lxqtFactory(r, getenv, home, lxqtScreenOff)
}

// LxqtSleepFactory returns the sleep factory for LXQt power management.
func LxqtSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return LxqtSleepFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxqtSleepFactoryWithEnv is LxqtSleepFactory with custom environment and home lookups.
func LxqtSleepFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.IdleTimer] {
	return lxqtFactory(r, getenv, home, lxqtSleep)
}

// lxqtAction reads and changes one idle action in the power settings.
type lxqtAction struct {
	get func(c *lxqtpower.Config, s lxqtpower.Source) (int, error)
	set func(c *lxqtpower.Config, s lxqtpower.Source, sec int) error
	// minSec is the shortest time the daemon accepts.
	minSec int
	// check rejects a change the session cannot carry out.
	check func(getenv func(string) string, home func() (string, error), sec int) error
}

var lxqtScreenOff = lxqtAction{
	get: (*lxqtpower.Config).ScreenOffTime,
	set: (*lxqtpower.Config).SetScreenOffTime,
	// A minute itself means never.
	minSec: lxqtpower.MonitorNever + 1,
	check: func(getenv func(string) string, home func() (string, error), sec int) error {
		if sec == 0 || !desktop.IsWayland(getenv) {
			return nil
		}
		ok, err := lxqtpower.TurnsOffOnWayland(getenv, home)
		if err == nil && !ok {
			err = errors.New("LXQt has no command to turn the screen off on Wayland; choose one in Power Management settings")
		}
		return err
	},
}

var lxqtSleep = lxqtAction{
	get: func(c *lxqtpower.Config, s lxqtpower.Source) (int, error) {
		if a := c.Action(s); a != lxqtpower.ActionSuspend && a != lxqtpower.ActionHibernate {
			return 0, nil
		}
		return c.ActionTime(s), nil
	},
	set: func(c *lxqtpower.Config, s lxqtpower.Source, sec int) error {
		action := c.Action(s)
		sleeps := action == lxqtpower.ActionSuspend || action == lxqtpower.ActionHibernate
		if sec == 0 {
			if sleeps {
				c.SetAction(s, lxqtpower.ActionNone)
			}
			return nil
		}
		if action == lxqtpower.ActionLock {
			return errors.New("LXQt has one idle action per power source and it locks the screen; turn the screensaver off first")
		}
		if err := c.FreeAction(s); err != nil {
			return err
		}
		if action != lxqtpower.ActionHibernate {
			c.SetAction(s, lxqtpower.ActionSuspend)
		}
		c.SetActionTime(s, sec)
		return nil
	},
	minSec: 60,
}

func lxqtFactory(r execx.Runner, getenv func(string) string, home func() (string, error), action lxqtAction) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     lxqtName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return lxqtpower.Probe(r, getenv, home) },
		New: func() (domain.IdleTimer, error) {
			return &lxqtTimer{r: r, getenv: getenv, home: home, action: action}, nil
		},
	}
}

type lxqtTimer struct {
	r      execx.Runner
	getenv func(string) string
	home   func() (string, error)
	action lxqtAction
}

// Status implements domain.IdleTimer.
func (b *lxqtTimer) Status() (domain.IdleTimeouts, error) {
	c, err := lxqtpower.Load(b.r, b.getenv, b.home)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	st := domain.IdleTimeouts{Backend: lxqtName}
	if !c.WatcherEnabled() {
		return st, nil
	}
	if st.ACSec, err = b.action.get(c, lxqtpower.AC); err != nil {
		return domain.IdleTimeouts{}, err
	}
	if st.BatterySec, err = b.action.get(c, lxqtpower.Battery); err != nil {
		return domain.IdleTimeouts{}, err
	}
	return st, nil
}

// SetTimeouts implements domain.IdleTimer.
func (b *lxqtTimer) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := update.Validate(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	requests := []struct {
		source lxqtpower.Source
		sec    *int
	}{{lxqtpower.AC, update.ACSec}, {lxqtpower.Battery, update.BatterySec}}
	for _, req := range requests {
		if req.sec == nil {
			continue
		}
		sec := *req.sec
		if sec != 0 && (sec < b.action.minSec || sec > lxqtpower.MaxSec) {
			return domain.IdleTimeouts{}, fmt.Errorf("invalid argument: LXQt needs 0 or %d to %d seconds (got %d)", b.action.minSec, lxqtpower.MaxSec, sec)
		}
		if b.action.check != nil {
			if err := b.action.check(b.getenv, b.home, sec); err != nil {
				return domain.IdleTimeouts{}, err
			}
		}
	}
	c, err := lxqtpower.Load(b.r, b.getenv, b.home)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if !c.WatcherEnabled() {
		return domain.IdleTimeouts{}, errors.New("LXQt's idle watcher is turned off (turn it on in Power Management settings)")
	}
	for _, req := range requests {
		if req.sec != nil {
			if err := b.action.set(c, req.source, *req.sec); err != nil {
				return domain.IdleTimeouts{}, err
			}
		}
	}
	if err := c.Save(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	st, err := b.Status()
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if update.ACSec != nil && st.ACSec != *update.ACSec || update.BatterySec != nil && st.BatterySec != *update.BatterySec {
		return domain.IdleTimeouts{}, fmt.Errorf("LXQt kept other timeouts: %d seconds on AC and %d on battery", st.ACSec, st.BatterySec)
	}
	return st, nil
}
