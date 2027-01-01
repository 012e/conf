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
	"conf/internal/tools/busctl"
	"conf/internal/tools/kconfig"
)

const (
	kscreenlockerName = "kscreenlocker"
	// kscreenlockerDefaultMin is KScreenLocker's built-in timeout in minutes.
	kscreenlockerDefaultMin = 5
)

var _ domain.Session = (*kscreenlockerBackend)(nil)

// KscreenlockerFactory returns the registry factory for the KDE Plasma screen locker.
func KscreenlockerFactory(r execx.Runner) registry.Factory[domain.Session] {
	return KscreenlockerFactoryWithEnv(r, os.Getenv)
}

// KscreenlockerFactoryWithEnv is KscreenlockerFactory with a custom environment lookup.
func KscreenlockerFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
		Name:     kscreenlockerName,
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
			return registry.OK(fmt.Sprintf("KDE Plasma %d session", plasma))
		},
		New: func() (domain.Session, error) {
			return &kscreenlockerBackend{r: r, plasma: desktop.PlasmaVersion(getenv, r.LookPath)}, nil
		},
	}
}

type kscreenlockerBackend struct {
	r      execx.Runner
	plasma int
}

func (b *kscreenlockerBackend) daemon() kconfig.Group {
	return kconfig.Open(b.r, "kscreenlockerrc").ForPlasma(b.plasma).Group("Daemon")
}

// minutes reads the saved timeout. Plasma 6.4 and later declare it as a floating-point number.
func (b *kscreenlockerBackend) minutes() (float64, error) {
	raw, err := b.daemon().String("Timeout", strconv.Itoa(kscreenlockerDefaultMin))
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("parse kscreenlockerrc [Daemon] Timeout: %w", err)
	}
	return n, nil
}

func (b *kscreenlockerBackend) Status() (domain.SessionState, error) {
	on, err := b.daemon().Bool("Autolock", true)
	if err != nil {
		return domain.SessionState{}, err
	}
	minutes, err := b.minutes()
	if err != nil {
		return domain.SessionState{}, err
	}
	st := domain.SessionState{Backend: kscreenlockerName}
	if sec := int(math.Round(minutes * 60)); on && sec > 0 {
		st.ScreenSaver, st.ScreenSaverSec = true, sec
	}
	return st, nil
}

// SetScreenSaverTimeout sets the idle time before the screen locks. 0 turns automatic locking off.
func (b *kscreenlockerBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 || sec%60 != 0 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: Plasma stores whole minutes, so the screensaver timeout must be 0 or a multiple of 60 seconds (got %d)", sec)
	}
	if sec > 0 {
		if err := b.daemon().SetInt("Timeout", sec/60); err != nil {
			return domain.SessionState{}, err
		}
	}
	return b.setAutolock(sec > 0)
}

// SetScreenSaver turns automatic locking on or off and keeps the saved timeout.
func (b *kscreenlockerBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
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
	if on {
		minutes, err := b.minutes()
		if err != nil {
			return domain.SessionState{}, err
		}
		if minutes <= 0 {
			if err := b.daemon().SetInt("Timeout", kscreenlockerDefaultMin); err != nil {
				return domain.SessionState{}, err
			}
		}
	}
	return b.setAutolock(on)
}

// setAutolock writes the switch and reloads the locker, which does not watch its config file.
func (b *kscreenlockerBackend) setAutolock(on bool) (domain.SessionState, error) {
	if err := b.daemon().SetBool("Autolock", on); err != nil {
		return domain.SessionState{}, err
	}
	locker := busctl.User(b.r, "org.freedesktop.ScreenSaver", "/ScreenSaver", "org.kde.screensaver")
	if err := locker.Call("configure"); err != nil {
		return domain.SessionState{}, fmt.Errorf("settings saved but the screen locker did not reload them: %w", err)
	}
	return b.Status()
}
