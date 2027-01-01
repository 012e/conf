package idle

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/xfconf"
)

const (
	xfceName         = "xfce"
	xfcePowerTool    = "xfce4-power-manager"
	xfcePowerChannel = "xfce4-power-manager"
	xfcePowerBus     = "org.xfce.PowerManager"
	xfceDPMSEnabled  = "dpms-enabled"

	// X sends DPMS timeouts as 16-bit seconds.
	xfceMaxScreenOffMin = math.MaxUint16 / 60
	// The suspend alarm is a 32-bit number of milliseconds.
	xfceMaxSleepMin = math.MaxUint32 / 60000
	// Before 4.19, 14 minutes meant never and the shortest real timeout was 15.
	xfceLegacyNeverMin = 14
)

var xfceVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// xfceSource is one power source with the power manager's built-in DPMS defaults in minutes.
type xfceSource struct {
	name             string
	sleepMin, offMin int
}

var (
	xfceAC      = xfceSource{name: "ac", sleepMin: 10, offMin: 15}
	xfceBattery = xfceSource{name: "battery", sleepMin: 5, offMin: 10}
)

// XfceScreenOffFactory returns the screen-off factory for Xfce Power Manager.
func XfceScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XfceScreenOffFactoryWithEnv(r, os.Getenv)
}

// XfceScreenOffFactoryWithEnv is XfceScreenOffFactory with a custom environment lookup.
func XfceScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return xfceFactory(r, getenv, func(p xfcePower) domain.IdleTimer { return xfceScreenOff{p} })
}

// XfceSleepFactory returns the sleep factory for Xfce Power Manager.
func XfceSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XfceSleepFactoryWithEnv(r, os.Getenv)
}

// XfceSleepFactoryWithEnv is XfceSleepFactory with a custom environment lookup.
func XfceSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return xfceFactory(r, getenv, func(p xfcePower) domain.IdleTimer { return xfceSleep{p} })
}

func xfceFactory(r execx.Runner, getenv func(string) string, timer func(xfcePower) domain.IdleTimer) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     xfceName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			// LXDE installs often use Xfce Power Manager too.
			if !desktop.Is(getenv, "xfce", "lxde") {
				return registry.OtherDesktop("not an Xfce or LXDE session")
			}
			if res := xfconf.Probe(r); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, xfcePowerTool); !ok {
				return registry.Missing(xfcePowerTool)
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if owned, err := busctl.HasOwner(r, xfcePowerBus); err != nil || !owned {
				return registry.Unreachable(xfcePowerTool, "Xfce Power Manager is not running")
			}
			return registry.OK("Xfce Power Manager is running")
		},
		New: func() (domain.IdleTimer, error) {
			legacy, err := xfceLegacy(r)
			if err != nil {
				return nil, err
			}
			return timer(xfcePower{c: xfconf.New(r), legacy: legacy}), nil
		},
	}
}

// xfceLegacy reports whether the power manager predates 4.19.
func xfceLegacy(r execx.Runner) (bool, error) {
	out, err := r.Run(xfcePowerTool, "--version")
	if err != nil {
		return false, err
	}
	m := xfceVersionRe.FindStringSubmatch(out)
	if m == nil {
		return false, fmt.Errorf("cannot read the %s version from %q", xfcePowerTool, out)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major == 4 && minor < 19, nil
}

type xfcePower struct {
	c      xfconf.Client
	legacy bool
}

func xfcePowerProperty(name string) string { return "/" + xfcePowerChannel + "/" + name }

func (p xfcePower) int(name string, def int) (int, error) {
	return p.c.Int(xfcePowerChannel, xfcePowerProperty(name), def)
}

func (p xfcePower) dpmsEnabled() (bool, error) {
	return p.c.Bool(xfcePowerChannel, xfcePowerProperty(xfceDPMSEnabled), true)
}

// xfceMinutes converts sec to whole minutes no larger than maxMin.
func xfceMinutes(sec, maxMin int) (int, error) {
	if sec%60 != 0 || sec/60 > maxMin {
		return 0, fmt.Errorf("invalid argument: Xfce stores whole minutes up to %d, so the timeout must be a multiple of 60 seconds (got %d)", maxMin, sec)
	}
	return sec / 60, nil
}

// xfceStatus reads both power sources with read.
func xfceStatus(read func(xfceSource) (int, error)) (domain.IdleTimeouts, error) {
	ac, err := read(xfceAC)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	battery, err := read(xfceBattery)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	return domain.IdleTimeouts{Backend: xfceName, ACSec: ac, BatterySec: battery}, nil
}

// xfceVerify reads back and compares the timeouts that were requested.
func xfceVerify(timer domain.IdleTimer, update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	st, err := timer.Status()
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if update.ACSec != nil && st.ACSec != *update.ACSec || update.BatterySec != nil && st.BatterySec != *update.BatterySec {
		return domain.IdleTimeouts{}, fmt.Errorf("xfconf kept other timeouts: %d seconds on AC and %d on battery (the setting may be locked by the administrator)", st.ACSec, st.BatterySec)
	}
	return st, nil
}

// xfceCheck validates every requested timeout before anything is written.
func xfceCheck(update domain.IdleTimeoutUpdate, check func(sec int) error) error {
	if err := update.Validate(); err != nil {
		return err
	}
	for _, sec := range []*int{update.ACSec, update.BatterySec} {
		if sec != nil {
			if err := check(*sec); err != nil {
				return err
			}
		}
	}
	return nil
}

// xfceScreenOff is the DPMS "sleep" and "switch off" stages, plus blanking before 4.19.
// All of them darken the screen, so the earliest one counts.
type xfceScreenOff struct{ xfcePower }

func (b xfceScreenOff) timeout(s xfceSource) (int, error) {
	var stages []int
	enabled, err := b.dpmsEnabled()
	if err != nil {
		return 0, err
	}
	if enabled {
		for name, def := range map[string]int{"sleep": s.sleepMin, "off": s.offMin} {
			v, err := b.int("dpms-on-"+s.name+"-"+name, def)
			if err != nil {
				return 0, err
			}
			stages = append(stages, v)
		}
	}
	if b.legacy {
		v, err := b.int("blank-on-"+s.name, 10)
		if err != nil {
			return 0, err
		}
		stages = append(stages, v)
	}
	first := 0
	for _, v := range stages {
		if v > 0 && (first == 0 || v < first) {
			first = v
		}
	}
	return first * 60, nil
}

// Status implements domain.IdleTimer.
func (b xfceScreenOff) Status() (domain.IdleTimeouts, error) { return xfceStatus(b.timeout) }

// SetTimeouts implements domain.IdleTimer.
func (b xfceScreenOff) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := xfceCheck(update, func(sec int) error {
		_, err := xfceMinutes(sec, xfceMaxScreenOffMin)
		return err
	}); err != nil {
		return domain.IdleTimeouts{}, err
	}
	enabled, err := b.dpmsEnabled()
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	enable := !enabled && (update.ACSec != nil && *update.ACSec > 0 || update.BatterySec != nil && *update.BatterySec > 0)
	for _, req := range []struct {
		source xfceSource
		sec    *int
	}{{xfceAC, update.ACSec}, {xfceBattery, update.BatterySec}} {
		off := 0
		if req.sec != nil {
			off = *req.sec / 60
		} else if !enable {
			continue
		}
		// An untouched source must stay "never" when DPMS is switched on for the other one.
		for _, kv := range []struct {
			name  string
			value int
		}{{"sleep", 0}, {"off", off}} {
			if err := b.c.SetUint(xfcePowerChannel, xfcePowerProperty("dpms-on-"+req.source.name+"-"+kv.name), kv.value); err != nil {
				return domain.IdleTimeouts{}, err
			}
		}
		if b.legacy && req.sec != nil {
			if err := b.c.SetInt(xfcePowerChannel, xfcePowerProperty("blank-on-"+req.source.name), 0); err != nil {
				return domain.IdleTimeouts{}, err
			}
		}
	}
	if enable {
		if err := b.c.SetBool(xfcePowerChannel, xfcePowerProperty(xfceDPMSEnabled), true); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	return xfceVerify(b, update)
}

// xfceSleep is inactivity-on-{ac,battery}. The action (suspend or hibernate) is left as set.
type xfceSleep struct{ xfcePower }

func (b xfceSleep) never() int {
	if b.legacy {
		return xfceLegacyNeverMin
	}
	return 0
}

func (b xfceSleep) timeout(s xfceSource) (int, error) {
	v, err := b.int("inactivity-on-"+s.name, b.never())
	if err != nil || v == b.never() {
		return 0, err
	}
	return max(v, 0) * 60, nil
}

// Status implements domain.IdleTimer.
func (b xfceSleep) Status() (domain.IdleTimeouts, error) { return xfceStatus(b.timeout) }

func (b xfceSleep) check(sec int) error {
	minutes, err := xfceMinutes(sec, xfceMaxSleepMin)
	if err == nil && b.legacy && minutes > 0 && minutes <= xfceLegacyNeverMin {
		return fmt.Errorf("invalid argument: this Xfce Power Manager needs 0 or at least 15 minutes before sleeping (got %d)", minutes)
	}
	return err
}

// SetTimeouts implements domain.IdleTimer.
func (b xfceSleep) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	if err := xfceCheck(update, b.check); err != nil {
		return domain.IdleTimeouts{}, err
	}
	for _, req := range []struct {
		source xfceSource
		sec    *int
	}{{xfceAC, update.ACSec}, {xfceBattery, update.BatterySec}} {
		if req.sec == nil {
			continue
		}
		minutes := *req.sec / 60
		if minutes == 0 {
			minutes = b.never()
		}
		if err := b.c.SetUint(xfcePowerChannel, xfcePowerProperty("inactivity-on-"+req.source.name), minutes); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	return xfceVerify(b, update)
}
