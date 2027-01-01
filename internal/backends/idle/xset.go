// Package idle implements the screen-off and sleep idle timers.
package idle

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const xsetName = "xset"

var reDPMSLine = regexp.MustCompile(`Standby:\s*(\d+)\s+Suspend:\s*(\d+)\s+Off:\s*(\d+)`)

// XsetScreenOffFactory returns the screen-off factory for plain X11 sessions (DPMS via xset).
func XsetScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XsetScreenOffFactoryWithEnv(r, os.Getenv)
}

// XsetScreenOffFactoryWithEnv is XsetScreenOffFactory with a custom environment lookup.
func XsetScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     xsetName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbeX11(getenv, xsetName); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, xsetName); !ok {
				return registry.Missing(xsetName)
			}
			return registry.OK("X11 session with xset")
		},
		New: func() (domain.IdleTimer, error) { return &xsetScreenOff{r: r}, nil },
	}
}

type xsetScreenOff struct {
	r execx.Runner
}

// parseDPMS returns the time until the screen goes dark from `xset q`, or 0 when DPMS is off.
// Standby, suspend and off all blank the screen, so the earliest enabled stage wins.
func parseDPMS(out string) int {
	if !strings.Contains(out, "DPMS is Enabled") {
		return 0
	}
	m := reDPMSLine.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	first := 0
	for _, raw := range m[1:] {
		if sec, _ := strconv.Atoi(raw); sec > 0 && (first == 0 || sec < first) {
			first = sec
		}
	}
	return first
}

func (b *xsetScreenOff) Status() (domain.IdleTimeouts, error) {
	out, err := b.r.Run(xsetName, "q")
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	sec := parseDPMS(out)
	return domain.IdleTimeouts{Backend: xsetName, ACSec: sec, BatterySec: sec}, nil
}

func (b *xsetScreenOff) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	sec, err := update.Single(xsetName)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if _, err := b.r.Run(xsetName, "dpms", "0", "0", strconv.Itoa(sec)); err != nil {
		return domain.IdleTimeouts{}, err
	}
	flag := "-dpms"
	if sec > 0 {
		flag = "+dpms"
	}
	if _, err := b.r.Run(xsetName, flag); err != nil {
		return domain.IdleTimeouts{}, err
	}
	st, err := b.Status()
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	// xset exits 0 even when the X server has no DPMS support.
	if st.ACSec != sec {
		return domain.IdleTimeouts{}, errors.New("xset did not change the screen-off timeout (the X server may not support DPMS)")
	}
	return st, nil
}
