package session

import (
	"errors"
	"fmt"
	"os"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/lxqtpower"
)

const lxqtName = "lxqt"

var lxqtSources = []lxqtpower.Source{lxqtpower.AC, lxqtpower.Battery}

// LxqtFactory returns the registry factory for LXQt's lock on idle.
func LxqtFactory(r execx.Runner) registry.Factory[domain.Session] {
	return LxqtFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxqtFactoryWithEnv is LxqtFactory with custom environment and home lookups.
func LxqtFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
		Name:     lxqtName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return lxqtpower.Probe(r, getenv, home) },
		New: func() (domain.Session, error) {
			return &lxqtLock{r: r, getenv: getenv, home: home}, nil
		},
	}
}

// lxqtLock is the "Lock screen" idle action of lxqt-powermanagement.
type lxqtLock struct {
	r      execx.Runner
	getenv func(string) string
	home   func() (string, error)
}

// Status implements domain.Session.
func (b *lxqtLock) Status() (domain.SessionState, error) {
	c, err := lxqtpower.Load(b.r, b.getenv, b.home)
	if err != nil {
		return domain.SessionState{}, err
	}
	st := domain.SessionState{Backend: lxqtName}
	for _, s := range lxqtSources {
		if c.WatcherEnabled() && c.Action(s) == lxqtpower.ActionLock {
			st.ScreenSaver, st.ScreenSaverSec = true, c.ActionTime(s)
			break
		}
	}
	return st, nil
}

// SetScreenSaverTimeout implements domain.Session. 0 stops locking on idle.
func (b *lxqtLock) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec != 0 && (sec < 60 || sec > lxqtpower.MaxSec) {
		return domain.SessionState{}, fmt.Errorf("invalid argument: LXQt needs 0 or 60 to %d seconds (got %d)", lxqtpower.MaxSec, sec)
	}
	return b.set(sec > 0, sec)
}

// SetScreenSaver implements domain.Session.
func (b *lxqtLock) SetScreenSaver(mode string) (domain.SessionState, error) {
	parsed, err := domain.ParseSwitchMode(mode, "screensaver")
	if err != nil {
		return domain.SessionState{}, err
	}
	on := parsed == domain.SwitchOn
	if parsed == domain.SwitchToggle {
		cur, err := b.Status()
		if err != nil {
			return cur, err
		}
		on = !cur.ScreenSaver
	}
	return b.set(on, 0)
}

// set turns locking on or off on both power sources. A sec of 0 keeps the saved time.
func (b *lxqtLock) set(on bool, sec int) (domain.SessionState, error) {
	c, err := lxqtpower.Load(b.r, b.getenv, b.home)
	if err != nil {
		return domain.SessionState{}, err
	}
	if !c.WatcherEnabled() {
		return domain.SessionState{}, errors.New("LXQt's idle watcher is turned off (turn it on in Power Management settings)")
	}
	for _, s := range lxqtSources {
		action := c.Action(s)
		if !on {
			if action == lxqtpower.ActionLock {
				c.SetAction(s, lxqtpower.ActionNone)
			}
			continue
		}
		if action == lxqtpower.ActionSuspend || action == lxqtpower.ActionHibernate {
			return domain.SessionState{}, errors.New("LXQt has one idle action per power source and it is set to sleep (the screen still locks before sleeping); turn idle sleep off first")
		}
		if err := c.FreeAction(s); err != nil {
			return domain.SessionState{}, err
		}
		c.SetAction(s, lxqtpower.ActionLock)
		if sec > 0 {
			c.SetActionTime(s, sec)
		}
	}
	if err := c.Save(); err != nil {
		return domain.SessionState{}, err
	}
	st, err := b.Status()
	if err == nil && (st.ScreenSaver != on || sec > 0 && st.ScreenSaverSec != sec) {
		err = errors.New("LXQt kept the previous screen lock setting")
	}
	return st, err
}
