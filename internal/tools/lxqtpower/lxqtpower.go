// Package lxqtpower reads and edits lxqt-powermanagement's idle settings. The daemon
// watches its settings file and applies changes at once.
package lxqtpower

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/inifile"
)

const (
	// Values of the idleness action keys, from LXQt::Power::Action and the settings dialog.
	ActionLock      = -2
	ActionNone      = -1
	ActionHibernate = 1
	ActionSuspend   = 4
	// ActionMonitorOff turns the screen off. Before 2.4 it is the only way to do that;
	// later releases still accept it but save a separate monitor time.
	ActionMonitorOff = 5

	// MaxSec is the longest time the settings hold: they are times of day shown as mm:ss.
	MaxSec = 3599
	// MonitorNever is the monitor time that disables turning the screen off.
	MonitorNever = 60
	// DefaultSec is the daemon's default idle time.
	DefaultSec = 900

	file    = "lxqt/lxqt-powermanagement.conf"
	section = "General"
	daemon  = "lxqt-powermanagement"
	busName = "org.lxqt.lxqt-powermanagement"

	// A QVariant holding a QTime: its type id, then milliseconds.
	timePrefix = "@Variant("
	timeType   = 15
)

// The version comes first, before those of liblxqt and Qt.
var versionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// Source is a power source as spelled in key names.
type Source string

// The two power sources.
const (
	AC      Source = "AC"
	Battery Source = "Battery"
)

// Config is the user's settings over the system-wide ones.
type Config struct {
	r     execx.Runner
	path  string
	user  *inifile.File
	stack inifile.Stack
}

// Load reads the settings.
func Load(r execx.Runner, getenv func(string) string, home func() (string, error)) (*Config, error) {
	dirs, err := inifile.ConfigDirs(getenv, home)
	if err != nil {
		return nil, err
	}
	stack, err := inifile.LoadStack(dirs, file)
	if err != nil {
		return nil, err
	}
	return &Config{r: r, path: filepath.Join(dirs[0], file), user: stack[0], stack: stack}, nil
}

// Probe passes in an LXQt session whose power daemon runs with its idle watcher on.
func Probe(r execx.Runner, getenv func(string) string, home func() (string, error)) registry.ProbeResult {
	if !desktop.Is(getenv, "lxqt") {
		return registry.OtherDesktop("not an LXQt session")
	}
	if res := busctl.Probe(r); !res.OK {
		return res
	}
	if owned, err := busctl.HasOwner(r, busName); err != nil || !owned {
		return registry.Unreachable("lxqt-powermanagement", "lxqt-powermanagement is not running")
	}
	c, err := Load(r, getenv, home)
	if err != nil {
		return registry.Fail("cannot read the LXQt power settings: " + err.Error())
	}
	if !c.WatcherEnabled() {
		return registry.NotApplicable("LXQt's idle watcher is turned off (turn it on in Power Management settings)")
	}
	return registry.OK("lxqt-powermanagement is running")
}

// WatcherEnabled reports whether the daemon acts on idle time at all.
func (c *Config) WatcherEnabled() bool {
	v, _ := c.stack.Lookup(section, "enableIdlenessWatcher")
	return v == "true"
}

func (c *Config) int(key string, def int) int {
	raw, ok := c.stack.Lookup(section, key)
	if n, err := strconv.Atoi(raw); ok && err == nil {
		return n
	}
	return def
}

// Action returns what happens after the idle time on s.
func (c *Config) Action(s Source) int {
	return c.int("idleness"+string(s)+"Action", c.int("idlenessAction", ActionNone))
}

// SetAction changes the idle action on s.
func (c *Config) SetAction(s Source, action int) {
	c.user.Set(section, "idleness"+string(s)+"Action", strconv.Itoa(action))
}

func (c *Config) seconds(key string, def int) int {
	raw, ok := c.stack.Lookup(section, key)
	if !ok {
		return def
	}
	body, ok := strings.CutPrefix(inifile.QtDecode(raw), timePrefix)
	if !ok {
		return def
	}
	var data []byte
	for _, r := range strings.TrimSuffix(body, ")") {
		data = append(data, byte(r))
	}
	if len(data) != 8 || binary.BigEndian.Uint32(data) != timeType {
		return def
	}
	ms := binary.BigEndian.Uint32(data[4:])
	if ms > 24*60*60*1000 {
		return def
	}
	return int(ms / 1000)
}

func (c *Config) setSeconds(key string, sec int) {
	data := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, timeType), uint32(sec)*1000)
	var b strings.Builder
	b.WriteString(timePrefix)
	for _, v := range data {
		b.WriteRune(rune(v))
	}
	b.WriteString(")")
	c.user.Set(section, key, inifile.QtEncode(b.String()))
}

// ActionTime returns the idle time before the action on s.
func (c *Config) ActionTime(s Source) int {
	legacy := min(max(c.int("idlenessTimeSecs", DefaultSec), 60), MaxSec)
	return c.seconds("idleness"+string(s)+"Time", legacy)
}

// SetActionTime changes the idle time before the action on s.
func (c *Config) SetActionTime(s Source, sec int) { c.setSeconds("idleness"+string(s)+"Time", sec) }

// hasMonitorTime reports whether the daemon has a monitor time besides the idle action.
// It ignores that time before 2.4.
func (c *Config) hasMonitorTime() (bool, error) {
	out, err := c.r.Run(daemon, "--version")
	if err != nil {
		return false, err
	}
	m := versionRe.FindStringSubmatch(out)
	if m == nil {
		return false, fmt.Errorf("cannot read the %s version from %q", daemon, out)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major > 2 || major == 2 && minor >= 4, nil
}

func monitorKey(s Source) string { return "monitorIdleness" + string(s) + "Time" }

// ScreenOffTime returns the idle time before the screen turns off on s, or 0 for never.
func (c *Config) ScreenOffTime(s Source) (int, error) {
	if c.Action(s) == ActionMonitorOff {
		return c.ActionTime(s), nil
	}
	sec := c.seconds(monitorKey(s), MonitorNever)
	if sec <= MonitorNever {
		return 0, nil
	}
	if ok, err := c.hasMonitorTime(); err != nil || !ok {
		return 0, err
	}
	return sec, nil
}

// SetScreenOffTime changes the screen-off time on s; 0 means never. Before 2.4 it takes
// the idle action, and fails if that locks the screen or sleeps.
func (c *Config) SetScreenOffTime(s Source, sec int) error {
	action := c.Action(s)
	if sec == 0 {
		sec = MonitorNever
	} else {
		ok, err := c.hasMonitorTime()
		if err != nil {
			return err
		}
		if !ok {
			if action != ActionNone && action != ActionMonitorOff {
				return errors.New("LXQt before 2.4 has one idle action per power source and it is already in use; turn the screensaver and idle sleep off first")
			}
			c.SetAction(s, ActionMonitorOff)
			c.SetActionTime(s, sec)
			return nil
		}
	}
	if action == ActionMonitorOff {
		c.SetAction(s, ActionNone)
	}
	c.setSeconds(monitorKey(s), sec)
	return nil
}

// FreeAction makes room for another idle action on s. If the action turns the screen off,
// that moves to the monitor time, or fails before 2.4.
func (c *Config) FreeAction(s Source) error {
	if c.Action(s) != ActionMonitorOff {
		return nil
	}
	ok, err := c.hasMonitorTime()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("LXQt before 2.4 has one idle action per power source and it turns the screen off; set screen-off to never first")
	}
	return c.SetScreenOffTime(s, c.ActionTime(s))
}

// TurnsOffOnWayland reports whether a command to turn the screen off on Wayland is set.
func TurnsOffOnWayland(getenv func(string) string, home func() (string, error)) (bool, error) {
	dirs, err := inifile.ConfigDirs(getenv, home)
	if err != nil {
		return false, err
	}
	if share := getenv("XDG_DATA_DIRS"); share != "" {
		dirs = append(dirs, filepath.SplitList(share)...)
	}
	stack, err := inifile.LoadStack(dirs, "lxqt/power.conf")
	if err != nil {
		return false, err
	}
	command, _ := stack.Lookup(section, "monitorOffCommand_wayland")
	return inifile.QtDecode(command) != "", nil
}

// Save writes the user's settings.
func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	return c.user.Save(c.path)
}
