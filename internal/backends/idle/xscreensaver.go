package idle

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/xscreensaver"
)

const (
	xscreensaverName = "xscreensaver"
	// xscreensaverOff is the mode that disables the daemon's idle handling.
	xscreensaverOff = "off"
	// XScreenSaver treats shorter DPMS timeouts as mistakes.
	xscreensaverMinSec = 10
)

// XscreensaverScreenOffFactory returns the screen-off factory for XScreenSaver, which
// overrides the X server's DPMS settings while it runs.
func XscreensaverScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XscreensaverScreenOffFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// XscreensaverScreenOffFactoryWithEnv is XscreensaverScreenOffFactory with custom environment and home lookups.
func XscreensaverScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     xscreensaverName,
		Priority: 105,
		Probe:    func() registry.ProbeResult { return xscreensaver.Probe(r, getenv) },
		New: func() (domain.IdleTimer, error) {
			return &xscreensaverScreenOff{r: r, home: home}, nil
		},
	}
}

type xscreensaverScreenOff struct {
	r    execx.Runner
	home func() (string, error)
}

// Status implements domain.IdleTimer.
func (b *xscreensaverScreenOff) Status() (domain.IdleTimeouts, error) {
	c, err := xscreensaver.Load(b.home)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	st := domain.IdleTimeouts{Backend: xscreensaverName}
	if !c.Bool("dpmsEnabled", false) || c.String("mode", "") == xscreensaverOff {
		return st, nil
	}
	first := 0
	for key, def := range map[string]int{"dpmsStandby": 7200, "dpmsSuspend": 7200, "dpmsOff": 14400} {
		sec, err := c.Seconds(key, def)
		if err != nil {
			return domain.IdleTimeouts{}, err
		}
		if sec > 0 && (first == 0 || sec < first) {
			first = sec
		}
	}
	st.ACSec, st.BatterySec = first, first
	return st, nil
}

// SetTimeouts implements domain.IdleTimer.
func (b *xscreensaverScreenOff) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	sec, err := update.Single("XScreenSaver")
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if sec != 0 && (sec < xscreensaverMinSec || sec > math.MaxUint16) {
		return domain.IdleTimeouts{}, fmt.Errorf("invalid argument: XScreenSaver needs 0 or %d to %d seconds (got %d)", xscreensaverMinSec, math.MaxUint16, sec)
	}
	c, err := xscreensaver.Load(b.home)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if sec > 0 && c.String("mode", "") == xscreensaverOff {
		return domain.IdleTimeouts{}, errors.New("XScreenSaver is disabled, which also disables turning the screen off; turn the screensaver on first")
	}
	c.Set("dpmsEnabled", "False")
	if sec > 0 {
		c.Set("dpmsEnabled", "True")
		c.Set("dpmsStandby", xscreensaver.Duration(0))
		c.Set("dpmsSuspend", xscreensaver.Duration(0))
		c.Set("dpmsOff", xscreensaver.Duration(sec))
	}
	if err := c.Save(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	if err := b.apply(sec); err != nil {
		return domain.IdleTimeouts{}, fmt.Errorf("settings saved but not applied yet: %w", err)
	}
	st, err := b.Status()
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if st.ACSec != sec {
		return domain.IdleTimeouts{}, fmt.Errorf("XScreenSaver settings still turn the screen off after %d seconds", st.ACSec)
	}
	return st, nil
}

// apply updates the X server at once, which XScreenSaver itself only does the next
// time it blanks the screen.
func (b *xscreensaverScreenOff) apply(sec int) error {
	if err := xscreensaver.Reload(b.r); err != nil {
		return err
	}
	if ok, _ := execx.HasCommand(b.r, xsetName); !ok {
		return nil
	}
	if sec == 0 {
		_, err := b.r.Run(xsetName, "-dpms")
		return err
	}
	if _, err := b.r.Run(xsetName, "dpms", "0", "0", strconv.Itoa(sec)); err != nil {
		return err
	}
	_, err := b.r.Run(xsetName, "+dpms")
	return err
}
