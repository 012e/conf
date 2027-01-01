package session

import (
	"errors"
	"fmt"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/xfconf"
)

const (
	xfceName         = "xfce"
	xfceSaverChannel = "xfce4-screensaver"
	xfceSaverEnabled = "/saver/enabled"
	xfceIdleEnabled  = "/saver/idle-activation/enabled"
	xfceIdleDelay    = "/saver/idle-activation/delay"
	// The delay is in minutes; the settings dialog allows up to a day.
	xfceDefaultDelay = 5
	xfceMaxDelay     = 1440
)

// XfceFactory returns the registry factory for Xfce Screensaver.
func XfceFactory(r execx.Runner) registry.Factory[domain.Session] {
	return XfceFactoryWithEnv(r, os.Getenv)
}

// XfceFactoryWithEnv is XfceFactory with a custom environment lookup.
func XfceFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
		Name:     xfceName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "xfce") {
				return registry.OtherDesktop("not an Xfce session")
			}
			if res := xfconf.Probe(r); !res.OK {
				return res
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if owned, err := busctl.HasOwner(r, "org.xfce.ScreenSaver"); err != nil || !owned {
				return registry.Unreachable("xfce4-screensaver", "Xfce Screensaver is not running")
			}
			return registry.OK("Xfce Screensaver is running")
		},
		New: func() (domain.Session, error) { return &xfceSaver{c: xfconf.New(r)}, nil },
	}
}

type xfceSaver struct {
	c xfconf.Client
}

// Status implements domain.Session.
func (b *xfceSaver) Status() (domain.SessionState, error) {
	saver, err := b.c.Bool(xfceSaverChannel, xfceSaverEnabled, true)
	if err != nil {
		return domain.SessionState{}, err
	}
	idle, err := b.c.Bool(xfceSaverChannel, xfceIdleEnabled, true)
	if err != nil {
		return domain.SessionState{}, err
	}
	minutes, err := b.c.Int(xfceSaverChannel, xfceIdleDelay, xfceDefaultDelay)
	if err != nil {
		return domain.SessionState{}, err
	}
	st := domain.SessionState{Backend: xfceName}
	if saver && idle {
		st.ScreenSaver, st.ScreenSaverSec = true, minutes*60
	}
	return st, nil
}

// SetScreenSaverTimeout implements domain.Session. 0 stops activation on idle.
func (b *xfceSaver) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 || sec%60 != 0 || sec/60 > xfceMaxDelay {
		return domain.SessionState{}, fmt.Errorf("invalid argument: Xfce stores whole minutes, so the screensaver timeout must be 0 or a multiple of 60 seconds up to %d (got %d)", xfceMaxDelay*60, sec)
	}
	if sec > 0 {
		if err := b.c.SetInt(xfceSaverChannel, xfceIdleDelay, sec/60); err != nil {
			return domain.SessionState{}, err
		}
	}
	st, err := b.enable(sec > 0)
	if err == nil && sec > 0 && st.ScreenSaverSec != sec {
		err = errors.New("xfconf kept the previous screensaver timeout")
	}
	return st, err
}

// SetScreenSaver implements domain.Session.
func (b *xfceSaver) SetScreenSaver(mode string) (domain.SessionState, error) {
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
	return b.enable(on)
}

// enable switches activation on idle. Manual locking keeps working when it is off.
func (b *xfceSaver) enable(on bool) (domain.SessionState, error) {
	if on {
		if err := b.c.SetBool(xfceSaverChannel, xfceSaverEnabled, true); err != nil {
			return domain.SessionState{}, err
		}
	}
	if err := b.c.SetBool(xfceSaverChannel, xfceIdleEnabled, on); err != nil {
		return domain.SessionState{}, err
	}
	st, err := b.Status()
	if err == nil && st.ScreenSaver != on {
		err = errors.New("xfconf kept the previous screensaver setting")
	}
	return st, err
}
