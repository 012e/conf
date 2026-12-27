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
		Name:     "xset",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, "xset"); !ok {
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

	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Screen Saver:"):
			inSS, inDPMS = true, false
		case strings.HasPrefix(t, "DPMS ("):
			inSS, inDPMS = false, true
		case inSS:
			if m := reSSTimeout.FindStringSubmatch(t); m != nil {
				v, _ := strconv.Atoi(m[1])
				st.ScreenSaver = v > 0
			}
		case inDPMS:
			if m := reDPMSLine.FindStringSubmatch(t); m != nil {
				st.StandbySec, _ = strconv.Atoi(m[1])
				st.SuspendSec, _ = strconv.Atoi(m[2])
				st.OffSec, _ = strconv.Atoi(m[3])
			} else if strings.Contains(t, "DPMS is Enabled") {
				st.Enabled = true
			} else if strings.Contains(t, "DPMS is Disabled") {
				st.Enabled = false
			} else if strings.HasPrefix(t, "Monitor is ") {
				st.Monitor = strings.TrimPrefix(t, "Monitor is ")
			}
		}
	}
	return st
}

func (b *xsetBackend) Status() (domain.SessionState, error) {
	if ok, _ := execx.HasCommand(b.r, "xset"); !ok {
		return domain.SessionState{}, fmt.Errorf("xset not found in PATH")
	}
	out, err := b.r.Run("xset", "q")
	if err != nil {
		return domain.SessionState{}, err
	}
	return ParseDPMS(out), nil
}

// SetSleep enables or disables DPMS directly (`xset +dpms` / `xset -dpms`).
func (b *xsetBackend) SetSleep(mode string) (domain.SessionState, error) {
	cur, err := b.Status()
	if err != nil {
		return cur, err
	}
	var arg string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "enable", "enabled":
		arg = "+dpms"
	case "off", "disable", "disabled":
		arg = "-dpms"
	case "", "toggle":
		if cur.Enabled {
			arg = "-dpms"
		} else {
			arg = "+dpms"
		}
	default:
		return cur, fmt.Errorf("invalid dpms mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("xset", arg); err != nil {
		return cur, err
	}
	return b.Status()
}

// SetScreenSaver enables or disables the X11 screen saver (`xset s on` / `xset s off`).
func (b *xsetBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
	cur, err := b.Status()
	if err != nil {
		return cur, err
	}
	var arg string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "enable", "enabled":
		arg = "on"
	case "off", "disable", "disabled":
		arg = "off"
	case "", "toggle":
		if cur.ScreenSaver {
			arg = "off"
		} else {
			arg = "on"
		}
	default:
		return cur, fmt.Errorf("invalid screensaver mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("xset", "s", arg); err != nil {
		return cur, err
	}
	return b.Status()
}
