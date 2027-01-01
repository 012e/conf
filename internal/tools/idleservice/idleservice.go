// Package idleservice runs idle tools as systemd user services that conf owns, so a timeout
// survives the command and can be read back from its unit file.
package idleservice

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/execx"
	"conf/internal/fsx"
	"conf/internal/registry"
)

// Names of the services, one per idle action.
const (
	Sleep     = "sleep"
	ScreenOff = "screen-off"
	Lock      = "lock"
)

const (
	systemctl = "systemctl"
	// Target starts every service conf manages, including after an edit or a new login.
	Target = "conf-idle.target"
	// settle is how long a tool gets to fail before the service counts as running.
	settle        = 700 * time.Millisecond
	ownedSection  = "[X-Conf]"
	ownedValue    = "conf"
	stateEnabled  = "enabled"
	stateActive   = "active"
	stateRunning  = "running"
	graphicalUnit = "graphical-session.target"
)

// sessionVars are copied into the systemd user manager so that services reach the display.
var sessionVars = []string{
	"DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "XDG_CURRENT_DESKTOP", "XDG_SESSION_ID",
	"SWAYSOCK", "HYPRLAND_INSTANCE_SIGNATURE", "NIRI_SOCKET",
}

// Service describes one idle service. Tool, Locker and TimeoutSec are stored in the unit.
type Service struct {
	Name        string
	Description string
	Tool        string
	Locker      string
	TimeoutSec  int
	// Wayland selects which display variable must be set for the service to start.
	Wayland bool
	Exec    []string
}

// State is what the unit file and systemd say about a service.
type State struct {
	Exists     bool
	Enabled    bool
	Active     bool
	Tool       string
	Locker     string
	TimeoutSec int
}

// Running reports whether the saved timeout is in effect and will be after a restart.
func (s State) Running() bool { return s.Exists && s.Enabled && s.Active }

// Manager writes and controls the services.
type Manager struct {
	r      execx.Runner
	getenv func(string) string
	sleep  func(time.Duration)
}

// New returns a Manager. A nil getenv means os.Getenv.
func New(r execx.Runner, getenv func(string) string) Manager {
	if getenv == nil {
		getenv = os.Getenv
	}
	return Manager{r: r, getenv: getenv, sleep: time.Sleep}
}

// WithSleep replaces the wait used before checking that a service stayed up.
func (m Manager) WithSleep(sleep func(time.Duration)) Manager {
	m.sleep = sleep
	return m
}

// Unit returns the unit name of the service called name.
func Unit(name string) string { return "conf-idle-" + name + ".service" }

// Probe checks that a systemd user manager answers.
func (m Manager) Probe() registry.ProbeResult {
	if _, err := m.r.LookPath(systemctl); err != nil {
		return registry.NotApplicable("needs systemd user services, but systemctl is not installed")
	}
	if _, err := m.run("show", "--property=Version"); err != nil {
		return registry.NotApplicable("needs systemd user services, but the user manager does not answer")
	}
	return registry.OK("systemd user services")
}

// State reads the service called name. A missing unit is the zero State.
func (m Manager) State(name string) (State, error) {
	path, err := m.path(Unit(name))
	if err != nil {
		return State{}, err
	}
	data, err := readOwned(path)
	if err != nil || data == nil {
		return State{}, err
	}
	conf := ownedKeys(data)
	st := State{Exists: true, Tool: conf["Tool"], Locker: conf["Locker"]}
	if st.TimeoutSec, err = strconv.Atoi(conf["TimeoutSec"]); err != nil {
		return State{}, fmt.Errorf("%s has no valid TimeoutSec: %w", path, err)
	}
	props, err := m.show(Unit(name), "ActiveState", "SubState", "UnitFileState")
	if err != nil {
		return State{}, err
	}
	st.Enabled = props["UnitFileState"] == stateEnabled
	st.Active = props["ActiveState"] == stateActive && props["SubState"] == stateRunning
	return st, nil
}

// Start writes, enables and (re)starts s. If it does not stay up, the previous unit and its
// state are restored.
func (m Manager) Start(s Service) error {
	unit := Unit(s.Name)
	path, err := m.path(unit)
	if err != nil {
		return err
	}
	prev, err := readOwned(path)
	if err != nil {
		return err
	}
	var before State
	if prev != nil {
		if before, err = m.State(s.Name); err != nil {
			return err
		}
	}
	if err := m.writeTarget(); err != nil {
		return err
	}
	if err := fsx.WriteAtomic(path, render(s)); err != nil {
		return err
	}
	if err := m.activate(unit); err != nil {
		if rerr := m.restore(unit, path, prev, before); rerr != nil {
			return errors.Join(err, fmt.Errorf("restoring the previous setting also failed: %w", rerr))
		}
		return err
	}
	return nil
}

func (m Manager) activate(unit string) error {
	var vars []string
	for _, name := range sessionVars {
		if m.getenv(name) != "" {
			vars = append(vars, name)
		}
	}
	if len(vars) > 0 {
		if _, err := m.run(append([]string{"import-environment"}, vars...)...); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unit}} {
		if _, err := m.run(args...); err != nil {
			return err
		}
	}
	// Clears an earlier start limit; it fails harmlessly for a unit that never ran.
	_, _ = m.run("reset-failed", unit)
	if _, err := m.run("restart", unit); err != nil {
		return err
	}
	m.sleep(settle)
	props, err := m.show(unit, "ActiveState", "SubState", "Result", "ExecMainStatus")
	if err != nil {
		return err
	}
	if props["ActiveState"] == stateActive && props["SubState"] == stateRunning {
		return nil
	}
	reason := fmt.Sprintf("%s/%s, result %s, exit status %s",
		props["ActiveState"], props["SubState"], props["Result"], props["ExecMainStatus"])
	if log, err := m.r.Run("journalctl", "--user", "--unit="+unit, "--lines=5", "--output=cat", "--no-pager"); err == nil {
		if log = strings.TrimSpace(log); log != "" {
			reason += ": " + strings.ReplaceAll(log, "\n", "; ")
		}
	}
	return fmt.Errorf("%s did not stay running (%s)", unit, reason)
}

func (m Manager) restore(unit, path string, prev []byte, before State) error {
	if prev == nil {
		return m.remove(unit, path)
	}
	if err := fsx.WriteAtomic(path, prev); err != nil {
		return err
	}
	enable, start := "disable", "stop"
	if before.Enabled {
		enable = "enable"
	}
	if before.Active {
		start = "restart"
	}
	for _, args := range [][]string{{"daemon-reload"}, {enable, unit}, {start, unit}} {
		if _, err := m.run(args...); err != nil {
			return err
		}
	}
	return nil
}

// Remove stops the service and deletes its unit. A missing unit is not an error.
func (m Manager) Remove(name string) error {
	unit := Unit(name)
	path, err := m.path(unit)
	if err != nil {
		return err
	}
	data, err := readOwned(path)
	if err != nil || data == nil {
		return err
	}
	return m.remove(unit, path)
}

func (m Manager) remove(unit, path string) error {
	if _, err := m.run("disable", "--now", unit); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	_, err := m.run("daemon-reload")
	return err
}

// Disable stops the service but keeps its unit, and with it the timeout.
func (m Manager) Disable(name string) error {
	st, err := m.State(name)
	if err != nil || !st.Exists {
		return err
	}
	_, err = m.run("disable", "--now", Unit(name))
	return err
}

// SessionTargetActive reports whether the session starts graphical-session.target, which
// brings the services back at the next login.
func (m Manager) SessionTargetActive() bool {
	props, err := m.show(graphicalUnit, "ActiveState")
	return err == nil && props["ActiveState"] == stateActive
}

// LoginHint tells the user how to start the services from a session that does not.
func (m Manager) LoginHint(wayland bool) string {
	vars := "DISPLAY XAUTHORITY XDG_SESSION_ID"
	if wayland {
		vars = "WAYLAND_DISPLAY DISPLAY XDG_CURRENT_DESKTOP"
		switch desktop.Compositor(m.getenv) {
		case desktop.CompositorSway:
			vars += " SWAYSOCK"
		case desktop.CompositorHyprland:
			vars += " HYPRLAND_INSTANCE_SIGNATURE"
		case desktop.CompositorNiri:
			vars += " NIRI_SOCKET"
		}
	}
	return "this session does not start graphical-session.target; to keep the timeout after the next login, " +
		"run this from your window manager's startup config or .xinitrc: " +
		"systemctl --user import-environment " + vars + " && systemctl --user restart " + Target
}

// Unmanaged warns about running idle daemons that are not conf's services.
func (m Manager) Unmanaged(names ...string) []string {
	own := map[string]bool{}
	for _, name := range []string{Sleep, ScreenOff, Lock} {
		if props, err := m.show(Unit(name), "MainPID"); err == nil {
			own[props["MainPID"]] = true
		}
	}
	var warnings []string
	for _, name := range names {
		// pgrep exits 1 when nothing matches.
		out, err := m.r.Run("pgrep", "-x", "-U", strconv.Itoa(os.Getuid()), name)
		if err != nil {
			continue
		}
		if slices.ContainsFunc(strings.Fields(out), func(pid string) bool { return !own[pid] }) {
			warnings = append(warnings, name+" is also running and is not managed by conf; it may act at other times")
		}
	}
	return warnings
}

func (m Manager) run(args ...string) (string, error) {
	return m.r.Run(systemctl, append([]string{"--user"}, args...)...)
}

func (m Manager) show(unit string, props ...string) (map[string]string, error) {
	out, err := m.run("show", "--property="+strings.Join(props, ","), unit)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[k] = v
		}
	}
	return values, nil
}

func (m Manager) path(unit string) (string, error) {
	dir := m.getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home := m.getenv("HOME")
		if home == "" {
			return "", errors.New("cannot find the config directory: HOME is not set")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "systemd", "user", unit), nil
}

func (m Manager) writeTarget() error {
	path, err := m.path(Target)
	if err != nil {
		return err
	}
	data, err := readOwned(path)
	if err != nil || data != nil {
		return err
	}
	return fsx.WriteAtomic(path, []byte("# Managed by conf.\n[Unit]\nDescription=conf idle services\n\n"+
		ownedSection+"\nManaged="+ownedValue+"\n"))
}

// readOwned returns the file at path, nil when there is none, and an error for a file or
// symlink (a masked unit) that conf did not create.
func readOwned(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode().IsRegular() {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if ownedKeys(data)["Managed"] == ownedValue {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s exists but conf did not create it; move it away to let conf manage it", path)
}

// ownedKeys returns the keys of the [X-Conf] section, which systemd ignores.
func ownedKeys(data []byte) map[string]string {
	keys := map[string]string{}
	in := false
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		s := strings.TrimSpace(string(line))
		if strings.HasPrefix(s, "[") {
			in = s == ownedSection
		} else if k, v, ok := strings.Cut(s, "="); ok && in {
			keys[k] = v
		}
	}
	return keys
}

var reBareArg = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+-]+$`)

// execLine quotes args for an Exec setting. systemd expands % specifiers everywhere and
// $ variables in every argument after the program.
func execLine(args []string) string {
	out := make([]string, len(args))
	for i, arg := range args {
		if reBareArg.MatchString(arg) {
			out[i] = arg
			continue
		}
		arg = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "%", "%%").Replace(arg)
		if i > 0 {
			arg = strings.ReplaceAll(arg, "$", "$$")
		}
		out[i] = `"` + arg + `"`
	}
	return strings.Join(out, " ")
}

func render(s Service) []byte {
	display := "DISPLAY"
	if s.Wayland {
		display = "WAYLAND_DISPLAY"
	}
	// The same login may later run a full desktop, which must not get a second idle timer.
	guard := `case ":$XDG_CURRENT_DESKTOP:" in *:` + strings.Join(desktop.FullDesktops, ":*|*:") + `:*) exit 1;; esac`
	return fmt.Appendf(nil, `# Managed by conf. Changes are overwritten.
[Unit]
Description=conf: %s
PartOf=%s %s
After=%s
ConditionEnvironment=%s
StartLimitIntervalSec=60
StartLimitBurst=3

[Service]
ExecCondition=%s
ExecStart=%s
Restart=on-failure
RestartSec=5
# Stopping the timer must not kill a running screen locker, which would unlock the screen.
KillMode=process

[Install]
WantedBy=%s %s

%s
Managed=%s
Tool=%s
Locker=%s
TimeoutSec=%d
`, s.Description, graphicalUnit, Target, graphicalUnit, display, execLine([]string{"/bin/sh", "-c", guard}), execLine(s.Exec),
		graphicalUnit, Target, ownedSection, ownedValue, s.Tool, s.Locker, s.TimeoutSec)
}
