package idle

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/idleservice"
	"conf/internal/tools/screenlock"
)

// This file serves window managers and wlroots compositors, which have no idle settings of
// their own: an idle daemon runs as a systemd user service that conf owns.

const (
	swayidleName  = "swayidle"
	xidlehookName = "xidlehook"
	xautolockName = "xautolock"

	xautolockMaxMin = 60
)

// wmUnmanaged are the daemons that could act on idle time next to conf's services.
var wmUnmanaged = []string{swayidleName, xidlehookName, xautolockName, "hypridle"}

// wmTool is an idle daemon and the session it works in.
type wmTool struct {
	name     string
	priority int
	wayland  bool
	// check rejects a timeout the daemon cannot express.
	check func(sec int) error
	// command builds the daemon's argument list. resume may be empty.
	command func(r execx.Runner, path string, sec int, run, resume string) []string
}

var wmSwayidle = wmTool{
	name: swayidleName, priority: 70, wayland: true,
	command: func(_ execx.Runner, path string, sec int, run, resume string) []string {
		// /dev/null keeps the user's own config, and its events, out of this instance.
		args := []string{path, "-C", "/dev/null", "timeout", strconv.Itoa(sec), run}
		if resume != "" {
			args = append(args, "resume", resume)
		}
		return args
	},
}

var wmXidlehook = wmTool{
	name: xidlehookName, priority: 60,
	command: func(r execx.Runner, path string, sec int, run, resume string) []string {
		args := []string{path}
		// Both flags depend on the version and build.
		help, _ := r.Run(path, "--help")
		for _, flag := range []string{"--not-when-audio", "--detect-sleep"} {
			if strings.Contains(help, flag) {
				args = append(args, flag)
			}
		}
		return append(args, "--timer", strconv.Itoa(sec), run, resume)
	},
}

var wmXautolock = wmTool{
	name: xautolockName, priority: 50,
	check: func(sec int) error {
		if sec%60 != 0 || sec/60 > xautolockMaxMin {
			return fmt.Errorf("invalid argument: xautolock counts whole minutes, so the timeout must be 0 or 1 to %d minutes (got %d seconds)", xautolockMaxMin, sec)
		}
		return nil
	},
	command: func(_ execx.Runner, path string, sec int, run, _ string) []string {
		return []string{path, "-time", strconv.Itoa(sec / 60), "-locker", run, "-detectsleep"}
	},
}

// wmPlan is what a service runs when the session has been idle long enough.
type wmPlan struct {
	run, resume, locker string
}

// wmAction is one idle action, kept in one service whichever daemon runs it.
type wmAction struct {
	service     string
	description string
	// probe reports whether the action itself can work here.
	probe func(r execx.Runner, getenv func(string) string) registry.ProbeResult
	plan  func(r execx.Runner, getenv func(string) string, wayland bool) (wmPlan, error)
}

var wmSleep = wmAction{
	service:     idleservice.Sleep,
	description: "suspend when idle",
	plan: func(r execx.Runner, getenv func(string) string, wayland bool) (wmPlan, error) {
		path, err := r.LookPath("systemctl")
		if err != nil {
			return wmPlan{}, err
		}
		suspend := []string{path, "suspend"}
		l, ok := screenlock.Find(r, getenv, wayland)
		if !ok {
			return wmPlan{run: screenlock.Quote(path) + " suspend"}, nil
		}
		return wmPlan{run: l.SuspendCommand(suspend...), locker: l.Name()}, nil
	},
}

var wmScreenOff = wmAction{
	service:     idleservice.ScreenOff,
	description: "turn the screen off when idle",
	probe: func(r execx.Runner, getenv func(string) string) registry.ProbeResult {
		if tool := wmPowerTool(getenv); tool != "" {
			if ok, _ := execx.HasCommand(r, tool); !ok {
				return registry.Missing(tool)
			}
		}
		return registry.OK("")
	},
	plan: func(r execx.Runner, getenv func(string) string, _ bool) (wmPlan, error) {
		path, err := r.LookPath(wmPowerTool(getenv))
		if err != nil {
			return wmPlan{}, err
		}
		bin := screenlock.Quote(path)
		switch desktop.Compositor(getenv) {
		case desktop.CompositorSway:
			return wmPlan{run: bin + ` 'output * power off'`, resume: bin + ` 'output * power on'`}, nil
		case desktop.CompositorHyprland:
			// Lua configs take a Lua call; older hyprlang configs reject it and take the dispatcher name.
			dpms := func(action, legacy string) string {
				return `[ "$(` + bin + ` dispatch 'hl.dsp.dpms({ action = "` + action + `" })')" = ok ] || ` +
					bin + ` dispatch dpms ` + legacy
			}
			return wmPlan{run: dpms("disable", "off"), resume: dpms("enable", "on")}, nil
		case desktop.CompositorNiri:
			return wmPlan{run: bin + " msg action power-off-monitors", resume: bin + " msg action power-on-monitors"}, nil
		default:
			return wmPlan{run: bin + ` --off '*'`, resume: bin + ` --on '*'`}, nil
		}
	},
}

// wmPowerTool is the program that switches monitors off in this compositor.
func wmPowerTool(getenv func(string) string) string {
	switch desktop.Compositor(getenv) {
	case desktop.CompositorSway:
		return "swaymsg"
	case desktop.CompositorHyprland:
		return "hyprctl"
	case desktop.CompositorNiri:
		return "niri"
	default:
		return "wlopm"
	}
}

// SwayidleSleepFactory returns the sleep factory for wlroots compositors.
func SwayidleSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return SwayidleSleepFactoryWithEnv(r, os.Getenv)
}

// SwayidleSleepFactoryWithEnv is SwayidleSleepFactory with a custom environment lookup.
func SwayidleSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return wmFactory(r, getenv, idleservice.New(r, getenv), wmSwayidle, wmSleep)
}

// XidlehookSleepFactory returns the sleep factory for X11 window managers using xidlehook.
func XidlehookSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XidlehookSleepFactoryWithEnv(r, os.Getenv)
}

// XidlehookSleepFactoryWithEnv is XidlehookSleepFactory with a custom environment lookup.
func XidlehookSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return wmFactory(r, getenv, idleservice.New(r, getenv), wmXidlehook, wmSleep)
}

// XautolockSleepFactory returns the sleep factory for X11 window managers using xautolock.
func XautolockSleepFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return XautolockSleepFactoryWithEnv(r, os.Getenv)
}

// XautolockSleepFactoryWithEnv is XautolockSleepFactory with a custom environment lookup.
func XautolockSleepFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return wmFactory(r, getenv, idleservice.New(r, getenv), wmXautolock, wmSleep)
}

// SwayidleScreenOffFactory returns the screen-off factory for wlroots compositors.
func SwayidleScreenOffFactory(r execx.Runner) registry.Factory[domain.IdleTimer] {
	return SwayidleScreenOffFactoryWithEnv(r, os.Getenv)
}

// SwayidleScreenOffFactoryWithEnv is SwayidleScreenOffFactory with a custom environment lookup.
func SwayidleScreenOffFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.IdleTimer] {
	return wmFactory(r, getenv, idleservice.New(r, getenv), wmSwayidle, wmScreenOff)
}

func wmFactory(r execx.Runner, getenv func(string) string, m idleservice.Manager, tool wmTool, action wmAction) registry.Factory[domain.IdleTimer] {
	return registry.Factory[domain.IdleTimer]{
		Name:     tool.name,
		Priority: tool.priority,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbeStandalone(getenv); !res.OK {
				return res
			}
			if !tool.wayland {
				if res := desktop.ProbeX11(getenv, tool.name); !res.OK {
					return res
				}
			} else if !desktop.IsWayland(getenv) {
				return registry.NotApplicable("not a Wayland session (" + tool.name + " needs a compositor)")
			}
			if ok, _ := execx.HasCommand(r, tool.name); !ok {
				return registry.Missing(tool.name)
			}
			if action.probe != nil {
				if res := action.probe(r, getenv); !res.OK {
					return res
				}
			}
			if res := m.Probe(); !res.OK {
				return res
			}
			return registry.OK(tool.name + " as a systemd user service")
		},
		New: func() (domain.IdleTimer, error) {
			return &wmTimer{r: r, getenv: getenv, m: m, tool: tool, action: action}, nil
		},
	}
}

type wmTimer struct {
	r      execx.Runner
	getenv func(string) string
	m      idleservice.Manager
	tool   wmTool
	action wmAction
}

func (b *wmTimer) Status() (domain.IdleTimeouts, error) {
	st, err := b.m.State(b.action.service)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	out := domain.IdleTimeouts{Backend: b.tool.name, Warnings: b.m.Unmanaged(wmUnmanaged...)}
	switch {
	case st.Running():
		out.ACSec, out.BatterySec = st.TimeoutSec, st.TimeoutSec
		if b.action.service == idleservice.Sleep && st.Locker == "" {
			out.Warnings = append(out.Warnings, "no screen locker was found, so the computer suspends without locking; install one of "+
				screenlock.Names(b.tool.wayland)+" and set the timeout again")
		}
	case st.Exists:
		out.Warnings = append(out.Warnings, fmt.Sprintf("%s is set to %d seconds but is not running; set the timeout again, or run systemctl --user restart %s",
			idleservice.Unit(b.action.service), st.TimeoutSec, idleservice.Target))
	}
	return out, nil
}

func (b *wmTimer) SetTimeouts(update domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	sec, err := update.Single(b.tool.name)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	if sec == 0 {
		if err := b.m.Remove(b.action.service); err != nil {
			return domain.IdleTimeouts{}, err
		}
		return b.Status()
	}
	if b.tool.check != nil {
		if err := b.tool.check(sec); err != nil {
			return domain.IdleTimeouts{}, err
		}
	}
	path, err := b.r.LookPath(b.tool.name)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	plan, err := b.action.plan(b.r, b.getenv, b.tool.wayland)
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	err = b.m.Start(idleservice.Service{
		Name:        b.action.service,
		Description: b.action.description,
		Tool:        b.tool.name,
		Locker:      plan.locker,
		TimeoutSec:  sec,
		Wayland:     b.tool.wayland,
		Exec:        b.tool.command(b.r, path, sec, plan.run, plan.resume),
	})
	if err != nil {
		return domain.IdleTimeouts{}, err
	}
	out, err := b.Status()
	if err == nil && !b.m.SessionTargetActive() {
		out.Warnings = append(out.Warnings, b.m.LoginHint(b.tool.wayland))
	}
	return out, err
}
