// Package kconfig wraps the KDE Frameworks kreadconfig and kwriteconfig CLIs, version 5 or 6.
package kconfig

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/execx"
	"conf/internal/registry"
)

func readTool(plasma int) string  { return "kreadconfig" + major(plasma) }
func writeTool(plasma int) string { return "kwriteconfig" + major(plasma) }

func major(plasma int) string {
	if plasma == 5 {
		return "5"
	}
	return "6"
}

// File is one KDE config file, such as "kcminputrc".
type File struct {
	r      execx.Runner
	name   string
	notify bool
	plasma int
}

// Open returns the config file called name, accessed with the KF6 tools.
func Open(r execx.Runner, name string) File {
	return File{r: r, name: name}
}

// ForPlasma returns a File accessed with the tools of that Plasma major version.
func (f File) ForPlasma(version int) File {
	f.plasma = version
	return f
}

// WithNotify returns a File whose writes tell running apps that watch it to reload.
func (f File) WithNotify() File {
	f.notify = true
	return f
}

// Probe passes when both KConfig tools of that Plasma major version are installed.
func Probe(r execx.Runner, plasma int) registry.ProbeResult {
	for _, tool := range []string{readTool(plasma), writeTool(plasma)} {
		if ok, _ := execx.HasCommand(r, tool); !ok {
			return registry.Missing(tool)
		}
	}
	return registry.OK("KConfig tools available")
}

// Group returns a group, or a nested group when given several names.
func (f File) Group(names ...string) Group {
	return Group{file: f, names: names}
}

// Group is a [group] or nested [group][subgroup] section of a File.
type Group struct {
	file  File
	names []string
}

func (g Group) args(key string) []string {
	args := []string{"--file", g.file.name}
	for _, name := range g.names {
		args = append(args, "--group", name)
	}
	return append(args, "--key", key)
}

func (g Group) parseError(key string, err error) error {
	return fmt.Errorf("parse %s [%s] %s: %w", g.file.name, strings.Join(g.names, "]["), key, err)
}

// String reads key, returning def when it is unset.
func (g Group) String(key, def string) (string, error) {
	out, err := g.file.r.Run(readTool(g.file.plasma), append(g.args(key), "--default", def)...)
	return strings.TrimSpace(out), err
}

// Int reads an integer key, returning def when it is unset.
func (g Group) Int(key string, def int) (int, error) {
	raw, err := g.String(key, strconv.Itoa(def))
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, g.parseError(key, err)
	}
	return n, nil
}

// Bool reads a boolean key, returning def when it is unset.
func (g Group) Bool(key string, def bool) (bool, error) {
	raw, err := g.String(key, strconv.FormatBool(def))
	if err != nil {
		return false, err
	}
	// KConfig also accepts on/off and yes/no.
	switch strings.ToLower(raw) {
	case "true", "on", "yes", "1":
		return true, nil
	case "false", "off", "no", "0":
		return false, nil
	}
	return false, g.parseError(key, fmt.Errorf("invalid boolean %q", raw))
}

func (g Group) set(key, typ, value string) error {
	args := append(g.args(key), "--type", typ)
	// "--" keeps values starting with a dash from being read as options.
	var tail []string
	if strings.HasPrefix(value, "-") {
		tail = []string{"--"}
	}
	return g.write(key, args, append(tail, value)...)
}

// write runs kwriteconfig and, for a watched file, announces the change to running apps.
func (g Group) write(key string, args []string, tail ...string) error {
	// kwriteconfig6 --notify can exit before its signal is sent, and kwriteconfig5 has no
	// such option, so the change is announced separately. --notify is for systems without busctl.
	announce := g.file.notify
	if hasBusctl, _ := execx.HasCommand(g.file.r, "busctl"); announce && g.file.plasma != 5 && !hasBusctl {
		args = append(args, "--notify")
		announce = false
	}
	if _, err := g.file.r.Run(writeTool(g.file.plasma), append(args, tail...)...); err != nil {
		return err
	}
	if !announce {
		return nil
	}
	// The signal KConfigWatcher listens for: a map of group name to changed keys, as byte arrays.
	signal := []string{"--user", "emit", "/" + g.file.name, "org.kde.kconfig.notify", "ConfigChanged", "a{saay}",
		"1", strings.Join(g.names, "\x1d"), "1", strconv.Itoa(len(key))}
	for _, c := range []byte(key) {
		signal = append(signal, strconv.Itoa(int(c)))
	}
	if _, err := g.file.r.Run("busctl", signal...); err != nil {
		return fmt.Errorf("%s saved but running apps were not told to reload it: %w", g.file.name, err)
	}
	return nil
}

// SetString writes a string key.
func (g Group) SetString(key, value string) error {
	return g.set(key, "string", value)
}

// SetInt writes an integer key.
func (g Group) SetInt(key string, value int) error {
	return g.set(key, "int", strconv.Itoa(value))
}

// SetBool writes a boolean key.
func (g Group) SetBool(key string, value bool) error {
	return g.set(key, "bool", strconv.FormatBool(value))
}

// Delete removes key so its default applies again.
func (g Group) Delete(key string) error {
	return g.write(key, append(g.args(key), "--delete"))
}
