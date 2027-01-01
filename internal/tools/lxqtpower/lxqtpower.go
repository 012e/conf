// Package lxqtpower reads and edits lxqt-powermanagement's idle settings. The daemon
// watches its settings file and applies changes at once.
package lxqtpower

import (
	"encoding/binary"
	"os"
	"path/filepath"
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
	// ActionMonitorOff is what older releases saved instead of a monitor time.
	ActionMonitorOff = 5

	// MaxSec is the longest time the settings hold: they are times of day shown as mm:ss.
	MaxSec = 3599
	// MonitorNever is the monitor time that disables turning the screen off.
	MonitorNever = 60
	// DefaultSec is the daemon's default idle time.
	DefaultSec = 900

	file    = "lxqt/lxqt-powermanagement.conf"
	section = "General"
	busName = "org.lxqt.lxqt-powermanagement"

	// A QVariant holding a QTime: its type id, then milliseconds.
	timePrefix = "@Variant("
	timeType   = 15
)

// Source is a power source as spelled in key names.
type Source string

// The two power sources.
const (
	AC      Source = "AC"
	Battery Source = "Battery"
)

// Config is the user's settings over the system-wide ones.
type Config struct {
	path  string
	user  *inifile.File
	stack inifile.Stack
}

// Load reads the settings.
func Load(getenv func(string) string, home func() (string, error)) (*Config, error) {
	dirs, err := inifile.ConfigDirs(getenv, home)
	if err != nil {
		return nil, err
	}
	stack, err := inifile.LoadStack(dirs, file)
	if err != nil {
		return nil, err
	}
	return &Config{path: filepath.Join(dirs[0], file), user: stack[0], stack: stack}, nil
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
	c, err := Load(getenv, home)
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

// ScreenOffTime returns the idle time before the screen turns off on s, or 0 for never.
func (c *Config) ScreenOffTime(s Source) int {
	if c.Action(s) == ActionMonitorOff {
		return c.ActionTime(s)
	}
	if sec := c.seconds("monitorIdleness"+string(s)+"Time", MonitorNever); sec > MonitorNever {
		return sec
	}
	return 0
}

// SetScreenOffTime changes the screen-off time on s; 0 means never.
func (c *Config) SetScreenOffTime(s Source, sec int) {
	if c.Action(s) == ActionMonitorOff {
		c.SetAction(s, ActionNone)
	}
	if sec == 0 {
		sec = MonitorNever
	}
	c.setSeconds("monitorIdleness"+string(s)+"Time", sec)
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
