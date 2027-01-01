package session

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

// Window managers and wlroots compositors have no lock setting of their own, so a systemd
// user service that conf owns starts the installed screen locker.

const (
	wmSwayidleName = "swayidle"
	wmXSSLockName  = "xss-lock"
	// wmDefaultSec is used when locking is switched on before any timeout was chosen.
	wmDefaultSec = 300
)

var _ domain.Session = (*wmLockBackend)(nil)

type wmLockTool struct {
	name     string
	priority int
	wayland  bool
	needs    []string
	// command builds the service's argument list.
	command func(paths []string, sec int, l screenlock.Locker) []string
}

var wmSwayidleLock = wmLockTool{
	name: wmSwayidleName, priority: 70, wayland: true, needs: []string{wmSwayidleName},
	command: func(paths []string, sec int, l screenlock.Locker) []string {
		// /dev/null keeps the user's own config, and its events, out of this instance.
		return []string{paths[0], "-C", "/dev/null", "timeout", strconv.Itoa(sec), l.LockCommand()}
	},
}

// xss-lock locks when the X screensaver starts, so the service also sets that timeout.
var wmXSSLock = wmLockTool{
	name: wmXSSLockName, priority: 40, needs: []string{wmXSSLockName, backendName},
	command: func(paths []string, sec int, l screenlock.Locker) []string {
		// A user service belongs to no login session, so name it. The shell reads the ID at
		// start because it changes with every login.
		words := []string{screenlock.Quote(paths[0]), `${XDG_SESSION_ID:+-s "$XDG_SESSION_ID"}`, "--"}
		for _, arg := range l.ForegroundCommand() {
			words = append(words, screenlock.Quote(arg))
		}
		script := screenlock.Quote(paths[1]) + " s " + strconv.Itoa(sec) + "; exec " + strings.Join(words, " ")
		return []string{"/bin/sh", "-c", script}
	},
}

// SwayidleFactory returns the session factory that locks wlroots compositors when idle.
func SwayidleFactory(r execx.Runner) registry.Factory[domain.Session] {
	return SwayidleFactoryWithEnv(r, os.Getenv)
}

// SwayidleFactoryWithEnv is SwayidleFactory with a custom environment lookup.
func SwayidleFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return wmLockFactory(r, getenv, idleservice.New(r, getenv), wmSwayidleLock)
}

// XSSLockFactory returns the session factory that locks X11 window managers when the X
// screensaver starts. It ranks below xset, so it is used only when asked for.
func XSSLockFactory(r execx.Runner) registry.Factory[domain.Session] {
	return XSSLockFactoryWithEnv(r, os.Getenv)
}

// XSSLockFactoryWithEnv is XSSLockFactory with a custom environment lookup.
func XSSLockFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Session] {
	return wmLockFactory(r, getenv, idleservice.New(r, getenv), wmXSSLock)
}

func wmLockFactory(r execx.Runner, getenv func(string) string, m idleservice.Manager, tool wmLockTool) registry.Factory[domain.Session] {
	return registry.Factory[domain.Session]{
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
			for _, name := range tool.needs {
				if ok, _ := execx.HasCommand(r, name); !ok {
					return registry.Missing(name)
				}
			}
			if res := m.Probe(); !res.OK {
				return res
			}
			return registry.OK(tool.name + " as a systemd user service")
		},
		New: func() (domain.Session, error) {
			return &wmLockBackend{r: r, getenv: getenv, m: m, tool: tool}, nil
		},
	}
}

type wmLockBackend struct {
	r      execx.Runner
	getenv func(string) string
	m      idleservice.Manager
	tool   wmLockTool
}

func (b *wmLockBackend) Status() (domain.SessionState, error) {
	st, err := b.m.State(idleservice.Lock)
	if err != nil {
		return domain.SessionState{}, err
	}
	out := domain.SessionState{Backend: b.tool.name}
	switch {
	case st.Running():
		out.ScreenSaver, out.ScreenSaverSec = true, st.TimeoutSec
	case st.Enabled:
		out.Warnings = append(out.Warnings, fmt.Sprintf("locking is set to %d seconds but is not running; set the timeout again, or run systemctl --user restart %s",
			st.TimeoutSec, idleservice.Target))
	}
	return out, nil
}

// SetScreenSaverTimeout locks the screen after sec idle seconds. 0 stops locking.
func (b *wmLockBackend) SetScreenSaverTimeout(sec int) (domain.SessionState, error) {
	if sec < 0 {
		return domain.SessionState{}, fmt.Errorf("invalid argument: screensaver timeout must be non-negative (got %d)", sec)
	}
	if sec == 0 {
		return b.off()
	}
	return b.on(sec)
}

// SetScreenSaver turns locking on or off. The timeout is kept while it is off.
func (b *wmLockBackend) SetScreenSaver(mode string) (domain.SessionState, error) {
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
	if !on {
		return b.off()
	}
	st, err := b.m.State(idleservice.Lock)
	if err != nil {
		return domain.SessionState{}, err
	}
	if st.TimeoutSec <= 0 {
		st.TimeoutSec = wmDefaultSec
	}
	return b.on(st.TimeoutSec)
}

func (b *wmLockBackend) off() (domain.SessionState, error) {
	if err := b.m.Disable(idleservice.Lock); err != nil {
		return domain.SessionState{}, err
	}
	return b.Status()
}

func (b *wmLockBackend) on(sec int) (domain.SessionState, error) {
	l, ok := screenlock.Find(b.r, b.getenv, b.tool.wayland)
	if !ok {
		return domain.SessionState{}, fmt.Errorf("no screen locker is installed; install one of %s", screenlock.Names(b.tool.wayland))
	}
	paths := make([]string, len(b.tool.needs))
	for i, name := range b.tool.needs {
		path, err := b.r.LookPath(name)
		if err != nil {
			return domain.SessionState{}, err
		}
		paths[i] = path
	}
	err := b.m.Start(idleservice.Service{
		Name:        idleservice.Lock,
		Description: "lock the screen when idle",
		Tool:        b.tool.name,
		Locker:      l.Name(),
		TimeoutSec:  sec,
		Wayland:     b.tool.wayland,
		Exec:        b.tool.command(paths, sec, l),
	})
	if err != nil {
		return domain.SessionState{}, err
	}
	out, err := b.Status()
	if err == nil && !b.m.SessionTargetActive() {
		out.Warnings = append(out.Warnings, b.m.LoginHint(b.tool.wayland))
	}
	return out, err
}
