package session

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "xset"

var (
	reDPMSLine  = regexp.MustCompile(`Standby:\s*(\d+)\s+Suspend:\s*(\d+)\s+Off:\s*(\d+)`)
	reSSTimeout = regexp.MustCompile(`timeout:\s*(\d+)`)
)

var _ domain.Session = (*xsetBackend)(nil)

// XsetFactory returns the registry factory for X11 screen sleep (DPMS) and screensaver control via xset.
func XsetFactory(r execx.Runner) registry.Factory[domain.Session] {
	return XsetFactoryWithEnv(r, os.Getenv)
}

// XsetFactoryWithEnv returns the xset session factory using the provided environment lookup.
func XsetFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Session]{
		Name:     backendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Fail("xset not found in PATH")
			}
			if getenv("WAYLAND_DISPLAY") != "" {
				return registry.OK("DISPLAY set (note: WAYLAND_DISPLAY also set, XWayland fallback)")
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

// ParseDPMS extracts DPMS and screensaver state from `xset q`.
func ParseDPMS(out string) domain.SessionState {
	var st domain.SessionState
	inSS := false
	inDPMS := false

	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Screen Saver:"):
			inSS, inDPMS = true, false
		case strings.HasPrefix(t, "DPMS ("):
			inSS, inDPMS = false, true
		case inSS:
			if m := reSSTimeout.FindStringSubmatch(t); m != nil {
				v, _ := strconv.Atoi(m[1])
				st.ScreenSaverSec = v
				st.ScreenSaver = v > 0
			}
		case inDPMS:
			m := reDPMSLine.FindStringSubmatch(t)
			switch {
			case m != nil:
				st.StandbySec, _ = strconv.Atoi(m[1])
				st.SuspendSec, _ = strconv.Atoi(m[2])
				st.OffSec, _ = strconv.Atoi(m[3])
			case strings.Contains(t, "DPMS is Enabled"):
				st.Enabled = true
			case strings.Contains(t, "DPMS is Disabled"):
				st.Enabled = false
			case strings.HasPrefix(t, "Monitor is "):
				st.Monitor = strings.TrimPrefix(t, "Monitor is ")
			}
		}
	}
	return st
}

func (b *xsetBackend) Status() (domain.SessionState, error) {
	out, err := b.r.Run(backendName, "q")
	if err != nil {
		return domain.SessionState{}, err
	}
	st := ParseDPMS(out)
	st.Backend = backendName
	return st, nil
}

const (
	xsetDPMSEnable  = "+dpms"
	xsetDPMSDisable = "-dpms"
	xsetOff         = "off"
)

// SetSleep enables or disables DPMS directly (`xset +dpms` / `xset -dpms`).
func (b *xsetBackend) SetSleep(mode string) (domain.SessionState, error) {
	parsed, err := domain.ParseSwitchMode(mode, "dpms")
	if err != nil {
		return domain.SessionState{}, err
	}
	var arg string
	var cur domain.SessionState
	switch parsed {
	case domain.SwitchOn:
		arg = xsetDPMSEnable
	case domain.SwitchOff:
		arg = xsetDPMSDisable
	case domain.SwitchToggle:
		cur, err = b.Status()
		if err != nil {
			return cur, err
		}
		if cur.Enabled {
			arg = xsetDPMSDisable
		} else {
			arg = xsetDPMSEnable
		}
	}
	if _, err := b.r.Run(backendName, arg); err != nil {
		return cur, err
	}
	return b.Status()
}

// SetSleepTimeouts updates DPMS standby, suspend, and off timeouts (in seconds).
// Nil fields preserve the current value reported by `xset q`.
// Setting any non-zero timeout automatically enables DPMS; setting all three to 0 disables DPMS.
func (b *xsetBackend) SetSleepTimeouts(t domain.SleepTimeouts) (domain.SessionState, error) {
	for _, field := range []struct {
		name string
		val  *int
	}{
		{"standby", t.StandbySec},
		{"suspend", t.SuspendSec},
		{xsetOff, t.OffSec},
	} {
		if field.val != nil && *field.val < 0 {
			return domain.SessionState{}, fmt.Errorf("invalid argument: %s timeout must be non-negative (got %d)", field.name, *field.val)
		}
	}

	needStatus := t.StandbySec == nil || t.SuspendSec == nil || t.OffSec == nil
	if !needStatus {
		if err := domain.ValidateSleepTimeouts(*t.StandbySec, *t.SuspendSec, *t.OffSec); err != nil {
			return domain.SessionState{}, err
		}
	}

	var cur domain.SessionState
	if needStatus {
		var err error
		cur, err = b.Status()
		if err != nil {
			return cur, err
		}
	}

	standby := cur.StandbySec
	if t.StandbySec != nil {
		standby = *t.StandbySec
	}
	suspend := cur.SuspendSec
	if t.SuspendSec != nil {
		suspend = *t.SuspendSec
	}
	off := cur.OffSec
	if t.OffSec != nil {
		off = *t.OffSec
	}

	if needStatus {
		if err := domain.ValidateSleepTimeouts(standby, suspend, off); err != nil {
			return cur, err
		}
	}

	if _, err := b.r.Run(
		backendName,
		"dpms",
		strconv.Itoa(standby),
		strconv.Itoa(suspend),
		strconv.Itoa(off),
	); err != nil {
		return cur, err
	}

	dpmsFlag := xsetDPMSDisable
	if standby > 0 || suspend > 0 || off > 0 {
		dpmsFlag = xsetDPMSEnable
	}
	if _, err := b.r.Run(backendName, dpmsFlag); err != nil {
		return cur, err
	}
	return b.Status()
}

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
