package idle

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

const deepinIdleName = "deepin"

// deepinIdleProps are the Power1 properties of one action, in seconds where 0 means never.
type deepinIdleProps struct {
	ac, battery string
}

// DeepinScreenOffFactory returns the screen-off factory for Deepin. A nil getenv means os.Getenv.
func DeepinScreenOffFactory(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.IdleTimer] {
	return deepinIdleFactory(r, getenv, deepinIdleProps{"LinePowerScreenBlackDelay", "BatteryScreenBlackDelay"})
}

// DeepinSleepFactory returns the sleep factory for Deepin. A nil getenv means os.Getenv.
func DeepinSleepFactory(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.IdleTimer] {
	return deepinIdleFactory(r, getenv, deepinIdleProps{"LinePowerSleepDelay", "BatterySleepDelay"})
}

func deepinIdleFactory(r execx.Runner, getenv desktop.Getenv, props deepinIdleProps) registry.Factory[domain.IdleTimer] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.IdleTimer]{
		Name:     deepinIdleName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return dde.Probe(r, getenv, dde.Power) },
		New: func() (domain.IdleTimer, error) {
			power, err := dde.Find(r, dde.Power)
			if err != nil {
				return nil, err
			}
			return &deepinIdleBackend{power: power, props: props}, nil
		},
	}
}

type deepinIdleBackend struct {
	power dde.Endpoint
	props deepinIdleProps
}

func (b *deepinIdleBackend) Status() (domain.IdleTimeouts, error) {
	st := domain.IdleTimeouts{Backend: deepinIdleName}
	if err := b.power.Get(&st.ACSec, b.props.ac); err != nil {
		return domain.IdleTimeouts{}, err
	}
	if err := b.power.Get(&st.BatterySec, b.props.battery); err != nil {
		return domain.IdleTimeouts{}, err
	}
	return st, nil
}

func (b *deepinIdleBackend) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := update.Validate(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	for _, sec := range []*int{update.ACSec, update.BatterySec} {
		if sec != nil && *sec > math.MaxInt32 {
			return domain.IdleTimeouts{}, fmt.Errorf("invalid argument: Deepin allows at most %d seconds (got %d)", math.MaxInt32, *sec)
		}
	}
	for _, w := range []struct {
		prop string
		sec  *int
	}{{b.props.ac, update.ACSec}, {b.props.battery, update.BatterySec}} {
		if w.sec == nil {
			continue
		}
		if err := b.power.Set(w.prop, "i", strconv.Itoa(*w.sec)); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	st, err := b.Status()
	if err != nil {
		return st, err
	}
	if update.ACSec != nil && st.ACSec != *update.ACSec || update.BatterySec != nil && st.BatterySec != *update.BatterySec {
		return st, fmt.Errorf("deepin kept the old timeout (AC %ds, battery %ds)", st.ACSec, st.BatterySec)
	}
	return st, nil
}
