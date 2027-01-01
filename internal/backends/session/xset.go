package session

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "xset"

var reSSTimeout = regexp.MustCompile(`timeout:\s*(\d+)`)

var _ domain.Session = (*xsetBackend)(nil)

// XsetFactory returns the registry factory for X11 screensaver control via xset.
func XsetFactory(r execx.Runner) registry.Factory[domain.Session] {
	return XsetFactoryWithEnv(r, os.Getenv)
}

// XsetFactoryWithEnv returns the xset session factory using the provided environment lookup.
func XsetFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
		Name:     backendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if desktop.ProbePlasma(getenv).OK {
				return registry.NotApplicable("KDE Plasma's screen locker owns the screensaver (use the kscreenlocker backend)")
			}
			if res := desktop.ProbeX11(getenv, backendName); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Missing("xset")
			}
			return registry.OK("X11 session with xset")
		},
		New: func() (domain.Session, error) {
			return &xsetBackend{r: r}, nil
		},
	}
}

type xsetBackend struct {
	r execx.Runner
}

// ParseScreenSaver extracts screensaver state from `xset q`.
func ParseScreenSaver(out string) domain.SessionState {
	_, section, _ := strings.Cut(out, "Screen Saver:")
	m := reSSTimeout.FindStringSubmatch(section)
	if m == nil {
		return domain.SessionState{}
	}
	sec, _ := strconv.Atoi(m[1])
	return domain.SessionState{ScreenSaver: sec > 0, ScreenSaverSec: sec}
}

func (b *xsetBackend) Status() (domain.SessionState, error) {
	out, err := b.r.Run(backendName, "q")
	if err != nil {
		return domain.SessionState{}, err
	}
	st := ParseScreenSaver(out)
	st.Backend = backendName
	return st, nil
}

const xsetOff = "off"

// SetScreenSaverTimeout sets the X11 screen saver timeout in seconds.
// A value of 0 disables the screen saver (`xset s off`).
func (b *xsetBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: screensaver timeout must be non-negative (got %d)", sec)
	}
	arg := xsetOff
	if sec > 0 {
		arg = strconv.Itoa(sec)
	}
	if _, err := b.r.Run(backendName, "s", arg); err != nil {
		return domain.SessionState{}, err
	}
	return b.Status()
}

// SetScreenSaver enables or disables the X11 screen saver (`xset s on` / `xset s off`).
func (b *xsetBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
	parsed, err := domain.ParseSwitchMode(mode, "screensaver")
	if err != nil {
		return domain.SessionState{}, err
	}
	var arg string
	var cur domain.SessionState
	switch parsed {
	case domain.SwitchOn:
		arg = "on"
	case domain.SwitchOff:
		arg = xsetOff
	case domain.SwitchToggle:
		cur, err = b.Status()
		if err != nil {
			return cur, err
		}
		if cur.ScreenSaver {
			arg = xsetOff
		} else {
			arg = "on"
		}
	}
	if _, err := b.r.Run(backendName, "s", arg); err != nil {
		return cur, err
	}
	return b.Status()
}
