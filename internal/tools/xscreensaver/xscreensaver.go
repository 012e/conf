// Package xscreensaver reads and edits the settings of the XScreenSaver daemon.
package xscreensaver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/execx"
	"conf/internal/fsx"
	"conf/internal/registry"
)

const (
	command = "xscreensaver-command"
	// appDefaults holds the values for keys the user's file leaves out.
	appDefaults = "/etc/X11/app-defaults/XScreenSaver"
)

// Probe passes in an X11 session with a running XScreenSaver daemon. GNOME and KDE
// Plasma have their own idle settings.
func Probe(r execx.Runner, getenv func(string) string) registry.ProbeResult {
	if res := desktop.ProbeX11(getenv, "XScreenSaver"); !res.OK {
		return res
	}
	if desktop.Is(getenv, "gnome", "kde") {
		return registry.NotApplicable("this desktop has its own idle settings")
	}
	if ok, _ := execx.HasCommand(r, command); !ok {
		return registry.Missing(command)
	}
	if _, err := r.Run(command, "-version"); err != nil {
		return registry.Unreachable("xscreensaver", "XScreenSaver is not running")
	}
	return registry.OK("XScreenSaver is running")
}

// Config is the user's settings file over the installed defaults.
type Config struct {
	path           string
	user, defaults []string
}

// Load reads the settings of the user whose home directory home returns.
func Load(home func() (string, error)) (*Config, error) {
	return load(home, appDefaults)
}

func load(home func() (string, error), defaultsPath string) (*Config, error) {
	dir, err := home()
	if err != nil {
		return nil, err
	}
	c := &Config{path: filepath.Join(dir, ".xscreensaver")}
	if c.user, err = readLines(c.path); err != nil {
		return nil, err
	}
	if c.defaults, err = readLines(defaultsPath); err != nil {
		return nil, err
	}
	return c, nil
}

func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}

// find returns the last line defining key, or -1. Defaults prefix keys with "*".
func find(lines []string, key string) (int, string) {
	for i := range slices.Backward(lines) {
		name, value, ok := strings.Cut(lines[i], ":")
		if ok && strings.TrimLeft(strings.TrimSpace(name), "*.") == key {
			return i, strings.TrimSpace(value)
		}
	}
	return -1, ""
}

// String returns the value of key, or def.
func (c *Config) String(key, def string) string {
	for _, lines := range [][]string{c.user, c.defaults} {
		if i, v := find(lines, key); i >= 0 {
			return v
		}
	}
	return def
}

// Bool returns a boolean key, or def.
func (c *Config) Bool(key string, def bool) bool {
	return strings.EqualFold(c.String(key, strconv.FormatBool(def)), "true")
}

// Seconds returns a duration key, written as hours:minutes:seconds or as plain minutes.
func (c *Config) Seconds(key string, def int) (int, error) {
	raw := c.String(key, "")
	if raw == "" {
		return def, nil
	}
	parts := strings.Split(raw, ":")
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 || len(parts) > 3 {
			return 0, fmt.Errorf("parse %s in %s: invalid duration %q", key, c.path, raw)
		}
		total = total*60 + n
	}
	if len(parts) == 1 {
		total *= 60
	}
	return total, nil
}

// Duration formats seconds as XScreenSaver writes them.
func Duration(sec int) string {
	return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

// Set changes key in the user's file. Call Save to write it.
func (c *Config) Set(key, value string) {
	line := key + ":\t" + value
	if i, _ := find(c.user, key); i >= 0 {
		c.user[i] = line
		return
	}
	c.user = append(c.user, line)
}

// Save writes the user's file. The daemon skips a file whose modification time is in the
// same second as the one it read last, so a second change in that second is dated later.
func (c *Config) Save() error {
	var last int64
	if info, err := os.Stat(c.path); err == nil {
		last = info.ModTime().Unix()
	}
	if err := fsx.WriteAtomic(c.path, []byte(strings.Join(c.user, "\n")+"\n")); err != nil {
		return err
	}
	info, err := os.Stat(c.path)
	if err != nil || info.ModTime().Unix() > last {
		return err
	}
	next := time.Unix(last+1, 0)
	return os.Chtimes(c.path, next, next)
}

// Reload makes the running daemon read its settings now, as xscreensaver-settings does.
// Any client message does that; without it the change applies within a minute.
func Reload(r execx.Runner) error {
	_, err := r.Run(command, "-deactivate")
	return err
}
