package session

import (
	"fmt"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const (
	gsettingsDelayKey  = "idle-delay"
	gsettingsSwitchKey = "idle-activation-enabled"
)

var _ domain.Session = (*gsettingsBackend)(nil)

// gsettingsScreensaver describes how one desktop stores its screensaver.
type gsettingsScreensaver struct {
	name, label string
	desktops    []string
	delaySchema string
	unitSec     int // seconds per unit of idle-delay
	// switchSchema holds idle-activation-enabled. Without it, an idle-delay of 0 means off.
	switchSchema string
	defaultDelay int // units written when turning on a screensaver that has no delay
}

// CinnamonFactory returns the registry factory for the Cinnamon screensaver.
func CinnamonFactory(r execx.Runner) registry.Factory[domain.Session] {
	return CinnamonFactoryWithEnv(r, os.Getenv)
}

// CinnamonFactoryWithEnv is CinnamonFactory with a custom environment lookup.
func CinnamonFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	// Cinnamon's screensaver ignores its idle-activation-enabled key, so only the delay counts.
	return gsettingsFactory(r, getenv, gsettingsScreensaver{
		name: "cinnamon", label: "Cinnamon", desktops: []string{"x-cinnamon", "cinnamon"},
		delaySchema: "org.cinnamon.desktop.session", unitSec: 1, defaultDelay: 900,
	})
}

// MateFactory returns the registry factory for the MATE screensaver.
func MateFactory(r execx.Runner) registry.Factory[domain.Session] {
	return MateFactoryWithEnv(r, os.Getenv)
}

// MateFactoryWithEnv is MateFactory with a custom environment lookup.
func MateFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return gsettingsFactory(r, getenv, gsettingsScreensaver{
		name: "mate", label: "MATE", desktops: []string{"mate"},
		delaySchema: "org.mate.session", unitSec: 60, defaultDelay: 5,
		switchSchema: "org.mate.screensaver",
	})
}

func gsettingsFactory(r execx.Runner, getenv func(string) string, s gsettingsScreensaver) registry.Factory[domain.Session] {
	client := gsettings.New(r)
	return registry.Factory[domain.Session]{
		Name:     s.name,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, s.desktops...) {
				return registry.OtherDesktop("not a " + s.label + " desktop session")
			}
			if s.switchSchema != "" {
				if res := client.Probe(s.switchSchema); !res.OK {
					return res
				}
			}
			return client.Probe(s.delaySchema)
		},
		New: func() (domain.Session, error) {
			return &gsettingsBackend{gs: client, s: s}, nil
		},
	}
}

type gsettingsBackend struct {
	gs gsettings.Client
	s  gsettingsScreensaver
}

func (b *gsettingsBackend) delay() (int, error) {
	return b.gs.Int(b.s.delaySchema, gsettingsDelayKey)
}

func (b *gsettingsBackend) Status() (domain.SessionState, error) {
	delay, err := b.delay()
	if err != nil {
		return domain.SessionState{}, err
	}
	on := delay > 0
	if b.s.switchSchema != "" {
		enabled, err := b.gs.Bool(b.s.switchSchema, gsettingsSwitchKey)
		if err != nil {
			return domain.SessionState{}, err
		}
		on = on && enabled
	}
	st := domain.SessionState{Backend: b.s.name}
	if on {
		st.ScreenSaver, st.ScreenSaverSec = true, delay*b.s.unitSec
	}
	return st, nil
}

// SetScreenSaverTimeout sets the idle time before the screensaver starts. 0 turns it off.
func (b *gsettingsBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: screensaver timeout must be non-negative (got %d)", sec)
	}
	if sec%b.s.unitSec != 0 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: %s stores whole minutes, so the screensaver timeout must be 0 or a multiple of 60 seconds (got %d)", b.s.label, sec)
	}
	// With a separate switch, the delay is kept while off: MATE also times sleep from it.
	if sec > 0 || b.s.switchSchema == "" {
		if err := b.gs.SetInt(b.s.delaySchema, gsettingsDelayKey, sec/b.s.unitSec); err != nil {
			return domain.SessionState{}, err
		}
	}
	if b.s.switchSchema != "" {
		if err := b.gs.SetBool(b.s.switchSchema, gsettingsSwitchKey, sec > 0); err != nil {
			return domain.SessionState{}, err
		}
	}
	return b.Status()
}

// SetScreenSaver turns the screensaver on or off. Turning Cinnamon's off forgets the delay,
// so turning it on again uses the default one.
func (b *gsettingsBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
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
	if !on {
		return b.SetScreenSaverTimeout(0)
	}
	delay, err := b.delay()
	if err != nil {
		return domain.SessionState{}, err
	}
	if delay <= 0 {
		delay = b.s.defaultDelay
	}
	return b.SetScreenSaverTimeout(delay * b.s.unitSec)
}
