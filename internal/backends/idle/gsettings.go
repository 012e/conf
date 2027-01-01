package idle

import (
	"fmt"
	"os"
	"slices"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const (
	gnomeSessionSchema = "org.gnome.desktop.session"
	gnomeIdleDelayKey  = "idle-delay"

	gsettingsSuspend   = "suspend"
	gsettingsHibernate = "hibernate"
	gsettingsNothing   = "nothing"

	cinnamonName = "cinnamon"
	mateName     = "mate"
	unityName    = "unity"

	gsettingsTimeoutKey = "sleep-inactive-%s-timeout"
	gsettingsTypeKey    = "sleep-inactive-%s-type"
)

// gsettingsPower describes the per-power-source keys of one desktop's power daemon.
// The %s in a key name stands for "ac" or "battery".
type gsettingsPower struct {
	schema     string
	timeoutKey string
	actionKey  string
	// offByAction turns sleep off by writing the "nothing" action, as GNOME does,
	// rather than by zeroing the timeout.
	offByAction bool
}

var (
	gnomeSleepKeys = gsettingsPower{
		schema: "org.gnome.settings-daemon.plugins.power", timeoutKey: gsettingsTimeoutKey,
		actionKey: gsettingsTypeKey, offByAction: true,
	}
	unitySleepKeys = gsettingsPower{
		schema: "com.canonical.unity.settings-daemon.plugins.power", timeoutKey: gsettingsTimeoutKey,
		actionKey: gsettingsTypeKey, offByAction: true,
	}
	cinnamonSleepKeys = gsettingsPower{
		schema: "org.cinnamon.settings-daemon.plugins.power", timeoutKey: gsettingsTimeoutKey,
		actionKey: gsettingsTypeKey,
	}
	mateSleepKeys = gsettingsPower{
		schema: "org.mate.power-manager", timeoutKey: "sleep-computer-%s",
		actionKey: "action-sleep-type-%s",
	}
)

// gsettingsDesktop says which sessions a factory serves.
type gsettingsDesktop struct {
	name   string // backend name
	label  string // desktop name in messages
	tokens []string
	schema string
}

// GsettingsScreenOffFactory returns the screen-off factory for the idle-delay key that
// GNOME, Budgie, Pantheon and Unity share.
func GsettingsScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return GsettingsScreenOffFactoryWithEnv(r, os.Getenv)
}

// GsettingsScreenOffFactoryWithEnv is GsettingsScreenOffFactory with a custom environment lookup.
func GsettingsScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	d := gsettingsDesktop{gsettings.Tool, "GNOME", []string{"gnome", "budgie", "pantheon", "unity"}, gnomeSessionSchema}
	return gsettingsFactory(r, getenv, d, func() domain.IdleTimer { return &gnomeScreenOff{gs: gsettings.New(r)} })
}

// GsettingsSleepFactory returns the sleep factory for GNOME's "Automatic Suspend" settings,
// which Budgie and Pantheon also use.
func GsettingsSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return GsettingsSleepFactoryWithEnv(r, os.Getenv)
}

// GsettingsSleepFactoryWithEnv is GsettingsSleepFactory with a custom environment lookup.
func GsettingsSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	d := gsettingsDesktop{gsettings.Tool, "GNOME", []string{"gnome", "budgie", "pantheon"}, gnomeSleepKeys.schema}
	return gsettingsFactory(r, getenv, d, func() domain.IdleTimer {
		actions := []string{gsettingsSuspend, gsettingsHibernate}
		// Budgie on Wayland drives swayidle, which only acts on "suspend".
		if desktop.Is(getenv, "budgie") && desktop.IsWayland(getenv) {
			actions = actions[:1]
		}
		return &gsettingsSleep{gs: gsettings.New(r), name: d.name, keys: gnomeSleepKeys, actions: actions}
	})
}

// UnitySleepFactory returns the sleep factory for Unity's power settings.
func UnitySleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return UnitySleepFactoryWithEnv(r, os.Getenv)
}

// UnitySleepFactoryWithEnv is UnitySleepFactory with a custom environment lookup.
func UnitySleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return gsettingsSleepFactory(r, getenv, gsettingsDesktop{unityName, "Unity", []string{"unity"}, unitySleepKeys.schema}, unitySleepKeys)
}

// CinnamonSleepFactory returns the sleep factory for Cinnamon's power settings.
func CinnamonSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return CinnamonSleepFactoryWithEnv(r, os.Getenv)
}

// CinnamonSleepFactoryWithEnv is CinnamonSleepFactory with a custom environment lookup.
func CinnamonSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return gsettingsSleepFactory(r, getenv, cinnamonDesktop(cinnamonSleepKeys.schema), cinnamonSleepKeys)
}

// MateSleepFactory returns the sleep factory for MATE Power Manager.
func MateSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return MateSleepFactoryWithEnv(r, os.Getenv)
}

// MateSleepFactoryWithEnv is MateSleepFactory with a custom environment lookup.
func MateSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return gsettingsSleepFactory(r, getenv, mateDesktop(mateSleepKeys.schema), mateSleepKeys)
}

// CinnamonScreenOffFactory returns the screen-off factory for Cinnamon's power settings.
func CinnamonScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return CinnamonScreenOffFactoryWithEnv(r, os.Getenv)
}

// CinnamonScreenOffFactoryWithEnv is CinnamonScreenOffFactory with a custom environment lookup.
func CinnamonScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return gsettingsBlankFactory(r, getenv, cinnamonDesktop(cinnamonSleepKeys.schema))
}

// MateScreenOffFactory returns the screen-off factory for MATE Power Manager.
func MateScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return MateScreenOffFactoryWithEnv(r, os.Getenv)
}

// MateScreenOffFactoryWithEnv is MateScreenOffFactory with a custom environment lookup.
func MateScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return gsettingsBlankFactory(r, getenv, mateDesktop(mateSleepKeys.schema))
}

func cinnamonDesktop(schema string) gsettingsDesktop {
	return gsettingsDesktop{cinnamonName, "Cinnamon", []string{"x-cinnamon", "cinnamon"}, schema}
}

func mateDesktop(schema string) gsettingsDesktop {
	return gsettingsDesktop{mateName, "MATE", []string{"mate"}, schema}
}

func gsettingsSleepFactory(r execx.Runner, getenv func(string) string, d gsettingsDesktop, keys gsettingsPower) registry.Factory[domain.IdleTimer] {
	return gsettingsFactory(r, getenv, d, func() domain.IdleTimer {
		return &gsettingsSleep{gs: gsettings.New(r), name: d.name, keys: keys, actions: []string{gsettingsSuspend, gsettingsHibernate}}
	})
}

// gsettingsBlankFactory serves desktops that store sleep-display-{ac,battery} next to their sleep keys.
func gsettingsBlankFactory(r execx.Runner, getenv func(string) string, d gsettingsDesktop) registry.Factory[domain.IdleTimer] {
	return gsettingsFactory(r, getenv, d, func() domain.IdleTimer {
		return &gsettingsBlank{gs: gsettings.New(r), name: d.name, schema: d.schema}
	})
}

func gsettingsFactory(r execx.Runner, getenv func(string) string, d gsettingsDesktop, timer func() domain.IdleTimer) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     d.name,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, d.tokens...) {
				return registry.OtherDesktop("not a " + d.label + " desktop session")
			}
			return gsettings.New(r).Probe(d.schema)
		},
		New: func() (domain.IdleTimer, error) { return timer(), nil },
	}
}

// gnomeScreenOff maps to a single idle-delay shared by both power sources.
type gnomeScreenOff struct {
	gs gsettings.Client
}

func (b *gnomeScreenOff) Status() (domain.IdleTimeouts, error) {
	sec, err := b.gs.Int(gnomeSessionSchema, gnomeIdleDelayKey)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return domain.IdleTimeouts{Backend: gsettings.Tool, ACSec: sec, BatterySec: sec}, nil
}

func (b *gnomeScreenOff) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	sec, err := update.Single("GNOME")
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if err := b.gs.SetInt(gnomeSessionSchema, gnomeIdleDelayKey, sec); err != nil {
		return domain.IdleTimeouts{}, err
	}
	return b.Status()
}

// gsettingsTimeouts reads one value per power source.
func gsettingsTimeouts(name string, read func(source string) (int, error)) (domain.IdleTimeouts, error) {
	ac, err := read("ac")
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	battery, err := read("battery")
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return domain.IdleTimeouts{Backend: name, ACSec: ac, BatterySec: battery}, nil
}

// gsettingsUpdate validates update and writes the power sources it names.
func gsettingsUpdate(update domain.IdleTimeoutUpdate, write func(source string, sec int) error) error {
	if err := update.Validate(); err != nil {
		return err
	}
	if update.ACSec != nil {
		if err := write("ac", *update.ACSec); err != nil {
			return err
		}
	}
	if update.BatterySec != nil {
		return write("battery", *update.BatterySec)
	}
	return nil
}

// gsettingsBlank maps to sleep-display-{ac,battery}, in seconds with 0 meaning never.
type gsettingsBlank struct {
	gs           gsettings.Client
	name, schema string
}

func (b *gsettingsBlank) Status() (domain.IdleTimeouts, error) {
	return gsettingsTimeouts(b.name, func(source string) (int, error) {
		sec, err := b.gs.Int(b.schema, "sleep-display-"+source)
		return max(sec, 0), err
	})
}

func (b *gsettingsBlank) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	err := gsettingsUpdate(update, func(source string, sec int) error {
		return b.gs.SetInt(b.schema, "sleep-display-"+source, sec)
	})
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return b.Status()
}

// gsettingsSleep maps to a timeout and an action per power source.
type gsettingsSleep struct {
	gs   gsettings.Client
	name string
	keys gsettingsPower
	// actions are the values that put the computer to sleep; the first is written to enable sleep.
	actions []string
}

func (b *gsettingsSleep) Status() (domain.IdleTimeouts, error) {
	return gsettingsTimeouts(b.name, b.timeout)
}

func (b *gsettingsSleep) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := gsettingsUpdate(update, b.setTimeout); err != nil {
		return domain.IdleTimeouts{}, err
	}
	return b.Status()
}

func (b *gsettingsSleep) sleeps(source string) (bool, error) {
	action, err := b.gs.String(b.keys.schema, fmt.Sprintf(b.keys.actionKey, source))
	return slices.Contains(b.actions, action), err
}

func (b *gsettingsSleep) timeout(source string) (int, error) {
	sleeps, err := b.sleeps(source)
	if err != nil || !sleeps {
		return 0, err
	}
	sec, err := b.gs.Int(b.keys.schema, fmt.Sprintf(b.keys.timeoutKey, source))
	return max(sec, 0), err
}

func (b *gsettingsSleep) setTimeout(source string, sec int) error {
	actionKey := fmt.Sprintf(b.keys.actionKey, source)
	timeoutKey := fmt.Sprintf(b.keys.timeoutKey, source)
	if sec == 0 {
		if b.keys.offByAction {
			return b.gs.Set(b.keys.schema, actionKey, gsettingsNothing)
		}
		return b.gs.SetInt(b.keys.schema, timeoutKey, 0)
	}
	sleeps, err := b.sleeps(source)
	if err != nil {
		return err
	}
	// Write the timeout first so enabling sleep never uses a stale, shorter one.
	if err := b.gs.SetInt(b.keys.schema, timeoutKey, sec); err != nil {
		return err
	}
	if sleeps {
		return nil
	}
	return b.gs.Set(b.keys.schema, actionKey, b.actions[0])
}
