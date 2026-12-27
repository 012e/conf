package display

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

var _ domain.DPMS = (*xsetDPMSBackend)(nil)

// XsetDPMSFactory returns the registry factory for X11 DPMS and screensaver control via xset.
func XsetDPMSFactory(r execx.Runner) registry.Factory[domain.DPMS] {
	return XsetDPMSFactoryWithEnv(r, os.Getenv)
}

// XsetDPMSFactoryWithEnv returns the xset DPMS factory using the provided environment lookup.
func XsetDPMSFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.DPMS] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.DPMS]{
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
		New: func() (domain.DPMS, error) {
			return &xsetDPMSBackend{r: r}, nil
		},
	}
}

type xsetDPMSBackend struct {
	r execx.Runner
}

// ParseDPMS extracts DPMS and screensaver state from `xset q`.
func ParseDPMS(out string) domain.DPMSState {
	var st domain.DPMSState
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

func (b *xsetDPMSBackend) GetDPMS() (domain.DPMSState, error) {
	if ok, _ := execx.HasCommand(b.r, "xset"); !ok {
		return domain.DPMSState{}, fmt.Errorf("xset not found in PATH")
	}
	out, err := b.r.Run("xset", "q")
	if err != nil {
		return domain.DPMSState{}, err
	}
	return ParseDPMS(out), nil
}

// SetDPMS enables or disables DPMS directly (`xset +dpms` / `xset -dpms`).
func (b *xsetDPMSBackend) SetDPMS(mode string) (domain.DPMSState, error) {
	cur, err := b.GetDPMS()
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
	return b.GetDPMS()
}

// SetScreenSaver enables or disables the X11 screen saver (`xset s on` / `xset s off`).
func (b *xsetDPMSBackend) SetScreenSaver(mode string) (domain.DPMSState, error) {
	cur, err := b.GetDPMS()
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
	return b.GetDPMS()
}
