package idle

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/tools/cosmicconfig"
)

const (
	cosmicIdleName      = "cosmic"
	cosmicIdleComponent = "com.system76.CosmicIdle"
	// cosmic-idle stores milliseconds in 32 bits.
	cosmicIdleMaxSec = math.MaxUint32 / 1000
)

// cosmicIdleKey is a cosmic-idle setting and its built-in default in milliseconds.
type cosmicIdleKey struct {
	name      string
	defaultMS uint64
}

var (
	cosmicScreenOffKey    = cosmicIdleKey{"screen_off_time", 15 * 60 * 1000}
	cosmicSleepACKey      = cosmicIdleKey{"suspend_on_ac_time", 30 * 60 * 1000}
	cosmicSleepBatteryKey = cosmicIdleKey{"suspend_on_battery_time", 15 * 60 * 1000}
)

// CosmicScreenOffFactory returns the screen-off factory for COSMIC. A nil getenv means os.Getenv.
// COSMIC locks the screen whenever it turns it off.
func CosmicScreenOffFactory(getenv desktop.Getenv) registry.Factory[domain.IdleTimer] {
	return cosmicIdleFactory(getenv, cosmicScreenOffKey, cosmicScreenOffKey)
}

// CosmicSleepFactory returns the sleep factory for COSMIC. A nil getenv means os.Getenv.
func CosmicSleepFactory(getenv desktop.Getenv) registry.Factory[domain.IdleTimer] {
	return cosmicIdleFactory(getenv, cosmicSleepACKey, cosmicSleepBatteryKey)
}

func cosmicIdleFactory(getenv desktop.Getenv, ac, battery cosmicIdleKey) registry.Factory[domain.IdleTimer] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.IdleTimer]{
		Name:     cosmicIdleName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "COSMIC") {
				return registry.OtherDesktop("not a COSMIC session")
			}
			return registry.OK("COSMIC session")
		},
		New: func() (domain.IdleTimer, error) {
			return &cosmicIdleBackend{config: cosmicconfig.Open(getenv, cosmicIdleComponent), ac: ac, battery: battery}, nil
		},
	}
}

type cosmicIdleBackend struct {
	config cosmicconfig.Component
	// ac and battery are the same key for an action that does not tell them apart.
	ac, battery cosmicIdleKey
}

// seconds reads a key of type Option<u32>; None means never.
func (b *cosmicIdleBackend) seconds(key cosmicIdleKey) (int, error) {
	ms := key.defaultMS
	raw, ok, err := b.config.Read(key.name)
	if err != nil {
		return 0, err
	}
	if ok {
		if raw == "None" {
			return 0, nil
		}
		inner, some := cosmicconfig.Unwrap(raw, "Some")
		if !some {
			return 0, fmt.Errorf("parse COSMIC %s: unexpected value %q", key.name, raw)
		}
		if ms, err = strconv.ParseUint(inner, 10, 32); err != nil {
			return 0, fmt.Errorf("parse COSMIC %s: %w", key.name, err)
		}
	}
	// Never report a short timeout as "never".
	return int((ms + 999) / 1000), nil
}

func (b *cosmicIdleBackend) Status() (domain.IdleTimeouts, error) {
	ac, err := b.seconds(b.ac)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	battery, err := b.seconds(b.battery)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return domain.IdleTimeouts{Backend: cosmicIdleName, ACSec: ac, BatterySec: battery}, nil
}

func (b *cosmicIdleBackend) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := update.Validate(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	if b.ac == b.battery {
		sec, err := update.Single(cosmicIdleName)
		if err != nil {
			return domain.IdleTimeouts{}, err
		}
		update = domain.IdleTimeoutUpdate{ACSec: &sec}
	}
	keys := []cosmicIdleKey{b.ac, b.battery}
	secs := []*int{update.ACSec, update.BatterySec}
	for _, sec := range secs {
		if sec != nil && *sec > cosmicIdleMaxSec {
			return domain.IdleTimeouts{}, fmt.Errorf("invalid argument: COSMIC allows at most %d seconds (got %d)", cosmicIdleMaxSec, *sec)
		}
	}
	for i, sec := range secs {
		if sec == nil {
			continue
		}
		value := "None"
		if *sec > 0 {
			value = fmt.Sprintf("Some(%d)", *sec*1000)
		}
		if err := b.config.Write(keys[i].name, value); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	st, err := b.Status()
	if err == nil && b.ac == cosmicScreenOffKey && st.ACSec > 0 {
		st.Warnings = append(st.Warnings, "COSMIC also locks the screen when it turns it off")
	}
	return st, err
}
