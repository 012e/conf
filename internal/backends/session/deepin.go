package session

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/dde"
)

const (
	deepinName           = "deepin"
	deepinACLockProp     = "LinePowerLockDelay"
	deepinBatLockProp    = "BatteryLockDelay"
	deepinACLockDefault  = 900
	deepinBatLockDefault = 300
)

var _ domain.Session = (*deepinBackend)(nil)

// DeepinFactory returns the registry factory for Deepin's automatic screen lock.
// A nil getenv means os.Getenv.
func DeepinFactory(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Session] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Session]{
		Name:     deepinName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return dde.Probe(r, getenv, dde.Power) },
		New: func() (domain.Session, error) {
			power, err := dde.Find(r, dde.Power)
			if err != nil {
				return nil, err
			}
			return &deepinBackend{power: power}, nil
		},
	}
}

type deepinBackend struct {
	power dde.Endpoint
}

func (b *deepinBackend) delays() (ac, battery int, err error) {
	if err := b.power.Get(&ac, deepinACLockProp); err != nil {
		return 0, 0, err
	}
	err = b.power.Get(&battery, deepinBatLockProp)
	return ac, battery, err
}

// Status reports the lock delay of the power source in use.
func (b *deepinBackend) Status() (domain.SessionState, error) {
	ac, battery, err := b.delays()
	if err != nil {
		return domain.SessionState{}, err
	}
	var onBattery bool
	if err := b.power.Get(&onBattery, "OnBattery"); err != nil {
		return domain.SessionState{}, err
	}
	sec := ac
	if onBattery {
		sec = battery
	}
	return domain.SessionState{Backend: deepinName, ScreenSaver: sec > 0, ScreenSaverSec: sec}, nil
}

func (b *deepinBackend) write(ac, battery int) (domain.SessionState, error) {
	for _, w := range []struct {
		prop string
		sec  int
	}{{deepinACLockProp, ac}, {deepinBatLockProp, battery}} {
		if err := b.power.Set(w.prop, "i", strconv.Itoa(w.sec)); err != nil {
			return domain.SessionState{}, err
		}
	}
	gotAC, gotBattery, err := b.delays()
	if err != nil {
		return domain.SessionState{}, err
	}
	if gotAC != ac || gotBattery != battery {
		return domain.SessionState{}, fmt.Errorf("deepin kept the old lock delay (AC %ds, battery %ds)", gotAC, gotBattery)
	}
	return b.Status()
}

// SetScreenSaverTimeout sets the idle time before the screen locks, on AC and battery.
// 0 turns automatic locking off.
func (b *deepinBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 || sec > math.MaxInt32 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: screensaver timeout must be 0 to %d seconds (got %d)", math.MaxInt32, sec)
	}
	return b.write(sec, sec)
}

// SetScreenSaver turns automatic locking on or off. Deepin has no separate switch, so
// turning it on again restores Deepin's default delays.
func (b *deepinBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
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
		return b.write(0, 0)
	}
	ac, battery, err := b.delays()
	if err != nil {
		return domain.SessionState{}, err
	}
	if ac <= 0 {
		ac = deepinACLockDefault
	}
	if battery <= 0 {
		battery = deepinBatLockDefault
	}
	return b.write(ac, battery)
}
