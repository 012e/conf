package session

import (
	"errors"
	"fmt"
	"os"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/xscreensaver"
)

const (
	xscreensaverName = "xscreensaver"
	// XScreenSaver's default timeout and its longest one, in seconds.
	xscreensaverDefaultSec = 600
	xscreensaverMaxSec     = 12 * 3600
	// xscreensaverNoLockSec is added to the lock delay while the screensaver is off.
	xscreensaverNoLockSec = 1000 * 3600
)

// XscreensaverFactory returns the registry factory for XScreenSaver, which ignores
// the X server's own screensaver timeout.
func XscreensaverFactory(r execx.Runner) registry.Factory[domain.Session] {
	return XscreensaverFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// XscreensaverFactoryWithEnv is XscreensaverFactory with custom environment and home lookups.
func XscreensaverFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
		Name:     xscreensaverName,
		Priority: 105,
		Probe:    func() registry.ProbeResult { return xscreensaver.Probe(r, getenv) },
		New: func() (domain.Session, error) {
			return &xscreensaverBackend{r: r, home: home}, nil
		},
	}
}

type xscreensaverBackend struct {
	r    execx.Runner
	home func() (string, error)
}

// Status implements domain.Session.
func (b *xscreensaverBackend) Status() (domain.SessionState, error) {
	c, err := xscreensaver.Load(b.home)
	if err != nil {
		return domain.SessionState{}, err
	}
	st := domain.SessionState{Backend: xscreensaverName}
	sec, err := c.Seconds("timeout", xscreensaverDefaultSec)
	if err != nil {
		return st, err
	}
	if c.String("mode", "") != "off" {
		st.ScreenSaver, st.ScreenSaverSec = true, sec
	}
	return st, nil
}

// SetScreenSaverTimeout implements domain.Session. 0 disables the screensaver.
func (b *xscreensaverBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec != 0 && (sec < 60 || sec > xscreensaverMaxSec) {
		return domain.SessionState{}, fmt.Errorf("invalid argument: XScreenSaver needs 0 or 60 to %d seconds (got %d)", xscreensaverMaxSec, sec)
	}
	return b.set(sec > 0, sec)
}

// SetScreenSaver implements domain.Session.
func (b *xscreensaverBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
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

// set switches the screensaver, keeping the chosen mode and, when sec is 0, the timeout.
func (b *xscreensaverBackend) set(on bool, sec int) (domain.SessionState, error) {
	c, err := xscreensaver.Load(b.home)
	if err != nil {
		return domain.SessionState{}, err
	}
	switch {
	case !on:
		c.Set("mode", "off")
	case c.String("mode", "") == "off":
		c.Set("mode", "blank")
	}
	if sec > 0 {
		c.Set("timeout", xscreensaver.Duration(sec))
	}
	if err := setLockDelay(c, on); err != nil {
		return domain.SessionState{}, err
	}
	if err := c.Save(); err != nil {
		return domain.SessionState{}, err
	}
	if err := xscreensaver.Reload(b.r); err != nil {
		return domain.SessionState{}, fmt.Errorf("settings saved but XScreenSaver did not reload them: %w", err)
	}
	st, err := b.Status()
	if err == nil && (st.ScreenSaver != on || sec > 0 && st.ScreenSaverSec != sec) {
		err = errors.New("XScreenSaver kept its previous setting")
	}
	return st, err
}

// setLockDelay keeps a disabled XScreenSaver from locking the screen: with its lock option
// on, it still locks after the timeout plus this delay. Turning that option off instead
// would lose the user's choice, and locking before suspend.
func setLockDelay(c *xscreensaver.Config, on bool) error {
	const key = "lockTimeout"
	sec, err := c.Seconds(key, 0)
	if err != nil {
		return err
	}
	// XScreenSaver's own settings window cuts the longer delay to its maximum.
	postponed := sec >= xscreensaverMaxSec
	switch {
	case on && postponed:
		c.Set(key, xscreensaver.Duration(max(0, sec-xscreensaverNoLockSec)))
	case !on && !postponed && c.Bool("lock", false):
		c.Set(key, xscreensaver.Duration(sec+xscreensaverNoLockSec))
	}
	return nil
}
