package idle

import (
	"fmt"
	"math"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/kconfig"
)

const (
	powerdevilName = "powerdevil"
	powerdevilFile = "powerdevilrc"

	// PowerDevil's PowerButtonAction values.
	kdeActionNone      = 0
	kdeActionSleep     = 1
	kdeActionHibernate = 2
	kdeActionUnset     = -1 // not a PowerDevil value
)

// Plasma 5's PowerDevil keeps its settings in another file, and a missing group means the
// action is off. It writes that file with its defaults the first time it starts.
const (
	powerdevil5File = "powermanagementprofilesrc"
	powerdevilBus   = "org.kde.Solid.PowerManagement"

	// PowerDevil 5's suspendType values.
	kde5Suspend       = 1
	kde5Hibernate     = 2
	kde5HybridSuspend = 4

	// PowerDevil 5 starts fading the screen 5 seconds early, so shorter timeouts break.
	kde5MinSec = 6
)

// kdeProfile is a PowerDevil power profile and its built-in default timeouts.
// The LowBattery profile is left to System Settings.
type kdeProfile struct {
	name         string
	screenOffSec int
	sleepSec     int
}

var (
	kdeAC      = kdeProfile{name: "AC", screenOffSec: 600, sleepSec: 900}
	kdeBattery = kdeProfile{name: "Battery", screenOffSec: 300, sleepSec: 600}
)

// PowerdevilScreenOffFactory returns the screen-off factory for KDE Plasma.
func PowerdevilScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return PowerdevilScreenOffFactoryWithEnv(r, os.Getenv)
}

// PowerdevilScreenOffFactoryWithEnv is PowerdevilScreenOffFactory with a custom environment lookup.
func PowerdevilScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return powerdevilFactory(r, getenv, kdeScreenOff{r: r}, kde5ScreenOff{r: r})
}

// PowerdevilSleepFactory returns the sleep factory for KDE Plasma.
func PowerdevilSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return PowerdevilSleepFactoryWithEnv(r, os.Getenv)
}

// PowerdevilSleepFactoryWithEnv is PowerdevilSleepFactory with a custom environment lookup.
func PowerdevilSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return powerdevilFactory(r, getenv, kdeSleep{r: r}, kde5Sleep{r: r})
}

func powerdevilFactory(r execx.Runner, getenv func(string) string, action6, action5 kdeAction) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     powerdevilName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(getenv); !res.OK {
				return res
			}
			plasma := desktop.PlasmaVersion(getenv, r.LookPath)
			if res := kconfig.Probe(r, plasma); !res.OK {
				return res
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			// Without a running PowerDevil the Plasma 5 settings may not exist yet.
			if plasma == 5 {
				if owned, err := busctl.HasOwner(r, powerdevilBus); err != nil || !owned {
					return registry.Unreachable("powerdevil", "PowerDevil is not running")
				}
			}
			return registry.OK(fmt.Sprintf("KDE Plasma %d session", plasma))
		},
		New: func() (domain.IdleTimer, error) {
			action := action6
			if desktop.PlasmaVersion(getenv, r.LookPath) == 5 {
				action = action5
			}
			return &powerdevilBackend{r: r, action: action}, nil
		},
	}
}

// kdeAction reads and writes the timeout of one idle action in a PowerDevil profile.
type kdeAction interface {
	timeout(p kdeProfile) (int, error)
	setTimeout(p kdeProfile, sec int) error
	// check rejects a timeout before anything is written.
	check(sec int) error
}

type powerdevilBackend struct {
	r      execx.Runner
	action kdeAction
}

func (b *powerdevilBackend) Status() (domain.IdleTimeouts, error) {
	ac, err := b.action.timeout(kdeAC)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	battery, err := b.action.timeout(kdeBattery)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return domain.IdleTimeouts{Backend: powerdevilName, ACSec: ac, BatterySec: battery}, nil
}

func (b *powerdevilBackend) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := update.Validate(); err != nil {
		return domain.IdleTimeouts{}, err
	}
	for _, sec := range []*int{update.ACSec, update.BatterySec} {
		if sec != nil {
			if err := b.action.check(*sec); err != nil {
				return domain.IdleTimeouts{}, err
			}
		}
	}
	if update.ACSec != nil {
		if err := b.action.setTimeout(kdeAC, *update.ACSec); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	if update.BatterySec != nil {
		if err := b.action.setTimeout(kdeBattery, *update.BatterySec); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	// PowerDevil does not watch its config file; System Settings makes the same call on save.
	pm := busctl.User(b.r, powerdevilBus, "/org/kde/Solid/PowerManagement", powerdevilBus)
	if err := pm.Call("refreshStatus"); err != nil {
		return domain.IdleTimeouts{}, fmt.Errorf("settings saved but PowerDevil did not reload them: %w", err)
	}
	return b.Status()
}

type kdeScreenOff struct {
	r execx.Runner
}

func (kdeScreenOff) check(int) error { return nil }

func (a kdeScreenOff) timeout(p kdeProfile) (int, error) {
	g := kdeGroup(a.r, p, "Display")
	on, err := g.Bool("TurnOffDisplayWhenIdle", true)
	if err != nil || !on {
		return 0, err
	}
	sec, err := g.Int("TurnOffDisplayIdleTimeoutSec", p.screenOffSec)
	return max(sec, 0), err
}

func (a kdeScreenOff) setTimeout(p kdeProfile, sec int) error {
	g := kdeGroup(a.r, p, "Display")
	if sec > 0 {
		if err := g.SetInt("TurnOffDisplayIdleTimeoutSec", sec); err != nil {
			return err
		}
	}
	return g.SetBool("TurnOffDisplayWhenIdle", sec > 0)
}

type kdeSleep struct {
	r execx.Runner
}

func (kdeSleep) check(int) error { return nil }

// currentAction returns the configured idle action, or PowerDevil's default when unset.
func (a kdeSleep) currentAction(p kdeProfile) (int, error) {
	action, err := kdeGroup(a.r, p, "SuspendAndShutdown").Int("AutoSuspendAction", kdeActionUnset)
	if err != nil || action != kdeActionUnset {
		return action, err
	}
	// PowerDevil does not suspend virtual machines by default.
	if _, err := a.r.Run("systemd-detect-virt", "--vm", "--quiet"); err == nil {
		return kdeActionNone, nil
	}
	return kdeActionSleep, nil
}

func (a kdeSleep) timeout(p kdeProfile) (int, error) {
	action, err := a.currentAction(p)
	if err != nil {
		return 0, err
	}
	if action != kdeActionSleep && action != kdeActionHibernate {
		return 0, nil
	}
	sec, err := kdeGroup(a.r, p, "SuspendAndShutdown").Int("AutoSuspendIdleTimeoutSec", p.sleepSec)
	return max(sec, 0), err
}

func (a kdeSleep) setTimeout(p kdeProfile, sec int) error {
	g := kdeGroup(a.r, p, "SuspendAndShutdown")
	action := kdeActionNone
	if sec > 0 {
		cur, err := a.currentAction(p)
		if err != nil {
			return err
		}
		action = kdeActionSleep
		if cur == kdeActionHibernate {
			action = cur
		}
		if err := g.SetInt("AutoSuspendIdleTimeoutSec", sec); err != nil {
			return err
		}
	}
	return g.SetInt("AutoSuspendAction", action)
}

func kdeGroup(r execx.Runner, p kdeProfile, group string) kconfig.Group {
	return kconfig.Open(r, powerdevilFile).Group(p.name, group)
}

func kde5Group(r execx.Runner, p kdeProfile, group string) kconfig.Group {
	return kconfig.Open(r, powerdevil5File).ForPlasma(5).Group(p.name, group)
}

func kde5Check(sec, maxSec int) error {
	if sec != 0 && (sec < kde5MinSec || sec > maxSec) {
		return fmt.Errorf("invalid argument: PowerDevil on Plasma 5 needs 0 or %d to %d seconds (got %d)", kde5MinSec, maxSec, sec)
	}
	return nil
}

func kde5Delete(g kconfig.Group, keys ...string) error {
	for _, key := range keys {
		if err := g.Delete(key); err != nil {
			return err
		}
	}
	return nil
}

// kde5ScreenOff is [profile][DPMSControl], whose idleTime is in seconds.
type kde5ScreenOff struct {
	r execx.Runner
}

// PowerDevil multiplies the value by 1000 in a 32-bit integer.
func (kde5ScreenOff) check(sec int) error { return kde5Check(sec, math.MaxInt32/1000) }

func (a kde5ScreenOff) timeout(p kdeProfile) (int, error) {
	sec, err := kde5Group(a.r, p, "DPMSControl").Int("idleTime", 0)
	return max(sec, 0), err
}

func (a kde5ScreenOff) setTimeout(p kdeProfile, sec int) error {
	g := kde5Group(a.r, p, "DPMSControl")
	if sec == 0 {
		// System Settings shows the action as off only when its whole group is gone.
		return kde5Delete(g, "idleTime", "lockBeforeTurnOff")
	}
	return g.SetInt("idleTime", sec)
}

// kde5Sleep is [profile][SuspendSession], whose idleTime is in milliseconds.
type kde5Sleep struct {
	r execx.Runner
}

func (kde5Sleep) check(sec int) error { return kde5Check(sec, math.MaxInt32/1000) }

// suspendType returns the configured idle action, or 0 when it is unset.
func (a kde5Sleep) suspendType(p kdeProfile) (int, error) {
	return kde5Group(a.r, p, "SuspendSession").Int("suspendType", 0)
}

// sleeps reports whether the action suspends, as opposed to shutting down or locking.
func (kde5Sleep) sleeps(action int) bool {
	return action == kde5Suspend || action == kde5Hibernate || action == kde5HybridSuspend
}

func (a kde5Sleep) timeout(p kdeProfile) (int, error) {
	action, err := a.suspendType(p)
	if err != nil || !a.sleeps(action) {
		return 0, err
	}
	ms, err := kde5Group(a.r, p, "SuspendSession").Int("idleTime", 0)
	return max(ms/1000, 0), err
}

func (a kde5Sleep) setTimeout(p kdeProfile, sec int) error {
	g := kde5Group(a.r, p, "SuspendSession")
	if sec == 0 {
		return kde5Delete(g, "idleTime", "suspendType", "suspendThenHibernate")
	}
	action, err := a.suspendType(p)
	if err != nil {
		return err
	}
	if !a.sleeps(action) {
		action = kde5Suspend
	}
	if err := g.SetInt("idleTime", sec*1000); err != nil {
		return err
	}
	return g.SetInt("suspendType", action)
}
