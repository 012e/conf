// Package screenlock knows how to run the installed screen lockers, including how to tell
// that the screen is locked before the computer suspends.
package screenlock

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"conf/internal/desktop"
	"conf/internal/execx"
)

const (
	slock    = "slock"
	i3lock   = "i3lock"
	hyprlock = "hyprlock"
)

// ready says how a locker reports that the screen is locked.
type ready int

const (
	// forks: the command returns once the screen is locked.
	forks ready = iota
	// runsCommand: the locker runs a given command once the screen is locked.
	runsCommand
	// silent: no signal, so give the locker a moment and check that it is still there.
	silent
)

type spec struct {
	name string
	// proc is the process that shows the screen is already locked. A second locker would fail.
	proc string
	// args lock the screen. fg keeps the locker in the foreground, for xss-lock.
	args, fg []string
	ready    ready
	// hook precedes the command of a runsCommand locker.
	hook []string
}

var x11 = []spec{
	{name: slock, proc: slock, ready: runsCommand},
	{name: "xsecurelock", proc: "xsecurelock", ready: runsCommand, hook: []string{"--"}},
	// Before i3lock, which it drives and which is therefore installed too.
	{name: "betterlockscreen", proc: i3lock, args: []string{"-l"}, ready: silent},
	{name: i3lock, proc: i3lock, args: []string{"-c", "000000"}, fg: []string{"-n", "-c", "000000"}},
	{name: "xlock", proc: "xlock", ready: silent},
	// physlock needs to be installed setuid root.
	{name: "physlock", proc: "physlock", args: []string{"-d"}, fg: []string{}},
}

var wayland = []spec{
	{name: "swaylock", proc: "swaylock", args: []string{"-f", "-c", "000000"}},
	{name: "waylock", proc: "waylock", args: []string{"-fork-on-lock"}},
	{name: "gtklock", proc: "gtklock", args: []string{"-d"}, ready: runsCommand, hook: []string{"-L"}},
	{name: hyprlock, proc: hyprlock, ready: silent},
}

// Locker is an installed screen locker.
type Locker struct {
	spec
	path string
}

// Name returns the locker's program name.
func (l Locker) Name() string { return l.name }

// Names lists the lockers Find looks for.
func Names(isWayland bool) string {
	specs := x11
	if isWayland {
		specs = wayland
	}
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.name
	}
	return strings.Join(names, ", ")
}

// Find returns the first installed locker that suits the session.
func Find(r execx.Runner, getenv func(string) string, isWayland bool) (Locker, bool) {
	specs, first := x11, ""
	if isWayland {
		specs = wayland
		if desktop.Compositor(getenv) == desktop.CompositorHyprland {
			first = hyprlock
		}
	} else if desktop.Is(getenv, "i3") {
		first = i3lock
	}
	if i := slices.IndexFunc(specs, func(s spec) bool { return s.name == first }); i > 0 {
		specs = append([]spec{specs[i]}, slices.Delete(slices.Clone(specs), i, i+1)...)
	}
	for _, s := range specs {
		// hyprlock exits at once without a config file.
		if s.name == hyprlock && !hasHyprlockConfig(getenv) {
			continue
		}
		if path, err := r.LookPath(s.name); err == nil {
			if s.name == slock && !slockRunsCommand(r, path) {
				s.ready = silent
			}
			return Locker{spec: s, path: path}, true
		}
	}
	return Locker{}, false
}

// slockRunsCommand reports whether this slock accepts a command to run after locking, which
// upstream removed after 1.7. An unknown option only prints the usage, which lists it.
func slockRunsCommand(r execx.Runner, path string) bool {
	out, err := r.Run(path, "-h")
	if err != nil {
		out = err.Error()
	}
	return strings.Contains(out, "[cmd")
}

func hasHyprlockConfig(getenv func(string) string) bool {
	dirs := []string{getenv("XDG_CONFIG_HOME"), "/etc/xdg", "/usr/share"}
	if dirs[0] == "" && getenv("HOME") != "" {
		dirs[0] = filepath.Join(getenv("HOME"), ".config")
	}
	return slices.ContainsFunc(dirs, func(dir string) bool {
		if dir == "" {
			return false
		}
		_, err := os.Stat(filepath.Join(dir, "hypr", "hyprlock.conf"))
		return err == nil
	})
}

var reBareWord = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+-]+$`)

// Quote quotes s for a POSIX shell.
func Quote(s string) string {
	if reBareWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func join(words ...string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = Quote(w)
	}
	return strings.Join(quoted, " ")
}

func (l Locker) locked() string {
	return `pgrep -x -U "$(id -u)" ` + l.proc + ` >/dev/null`
}

// LockCommand is a shell command that locks the screen unless it is locked already.
func (l Locker) LockCommand() string {
	return l.locked() + " || exec " + join(append([]string{l.path}, l.args...)...)
}

// ForegroundCommand is the argument list that locks the screen and returns after unlocking.
func (l Locker) ForegroundCommand() []string {
	args := l.args
	if l.fg != nil {
		args = l.fg
	}
	return append([]string{l.path}, args...)
}

// SuspendCommand is a shell command that locks the screen and only then runs suspend.
// It does not suspend when the locker fails.
func (l Locker) SuspendCommand(suspend ...string) string {
	lock := join(append([]string{l.path}, l.args...)...)
	then := join(suspend...)
	var cmd string
	switch l.ready {
	case forks:
		cmd = lock + " && exec " + then
	case runsCommand:
		hooked := append([]string{l.path}, l.args...)
		hooked = append(hooked, l.hook...)
		if slices.Equal(l.hook, []string{"-L"}) {
			// The hook takes the whole command as one argument.
			hooked = append(hooked, then)
		} else {
			hooked = append(hooked, suspend...)
		}
		cmd = "exec " + join(hooked...)
	case silent:
		cmd = lock + ` & p=$!; sleep 2; kill -0 "$p" 2>/dev/null && ` + then + `; wait "$p"`
	}
	return "if " + l.locked() + "; then exec " + then + "; fi; " + cmd
}
