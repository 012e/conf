package screenlock_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/tools/screenlock"
)

type paths []string

func (p paths) LookPath(name string) (string, error) {
	if slices.Contains(p, name) {
		return "/opt/my bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (paths) Run(string, ...string) (string, error) { return "", nil }

func TestFind(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "hypr"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "hypr", "hyprlock.conf"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		installed paths
		desktop   string
		home      string
		wayland   bool
		want      string
	}{
		{"x11 order", paths{"i3lock", "slock"}, "dwm", "", false, "slock"},
		{"i3 prefers i3lock", paths{"i3lock", "slock"}, "i3", "", false, "i3lock"},
		{"betterlockscreen before its i3lock", paths{"i3lock", "betterlockscreen"}, "", "", false, "betterlockscreen"},
		{"x11 none", paths{"swaylock"}, "", "", false, ""},
		{"sway", paths{"swaylock", "hyprlock"}, "sway", home, true, "swaylock"},
		{"hyprland", paths{"swaylock", "hyprlock"}, "Hyprland", home, true, "hyprlock"},
		{"hyprlock without config", paths{"hyprlock"}, "Hyprland", t.TempDir(), true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop, "HOME": tc.home}
			l, ok := screenlock.Find(tc.installed, func(k string) string { return env[k] }, tc.wayland)
			if ok != (tc.want != "") || (ok && l.Name() != tc.want) {
				t.Fatalf("found %v %q, want %q", ok, l.Name(), tc.want)
			}
		})
	}
}

// slockNoHook is a slock built without the post-lock command.
const slockNoHook = "slock-without-command"

// Runs each suspend command in a real shell against stand-in programs: suspend must happen
// after a successful lock, and not after a failed one.
func TestSuspendCommand(t *testing.T) {
	t.Parallel()
	for _, wayland := range []bool{false, true} {
		names := strings.Split(screenlock.Names(wayland), ", ")
		if !wayland {
			names = append(names, slockNoHook)
		}
		for _, name := range names {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				for _, fail := range []bool{false, true} {
					// betterlockscreen and xlock give no signal; the test waits their two seconds.
					log := run(t, name, wayland, fail)
					suspended := strings.Contains(log, "suspend\n")
					if suspended == fail {
						t.Errorf("fail=%v: suspended=%v, log %q", fail, suspended, log)
					}
				}
			})
		}
	}
}

func run(t *testing.T, name string, wayland, fail bool) string {
	t.Helper()
	hook := name != slockNoHook
	if !hook {
		name = "slock"
	}
	dir := filepath.Join(t.TempDir(), "my bin")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	// The stand-in locker runs whatever follows "--" or "-L", or the rest of slock's arguments.
	locker := "#!/bin/sh\necho locked >>" + screenlock.Quote(log) + "\n"
	switch {
	case fail:
		locker = "#!/bin/sh\nexit 1\n"
	case name == "slock" && hook:
		locker += `[ $# -gt 0 ] && "$@"` + "\n"
	case name == "xsecurelock":
		locker += `shift; "$@"` + "\n"
	case name == "gtklock":
		locker += `[ "$2" = -L ] && eval "$3"` + "\n"
	case name == "slock" || name == "betterlockscreen" || name == "xlock" || name == "hyprlock":
		locker += "sleep 3\n"
	}
	write := func(file, text string) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(name, locker)
	write("pgrep", "#!/bin/sh\nexit 1\n")
	write("systemctl", "#!/bin/sh\necho \"$1\" >>"+screenlock.Quote(log)+"\n")

	conf := t.TempDir()
	if err := os.MkdirAll(filepath.Join(conf, "hypr"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conf, "hypr", "hyprlock.conf"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, ok := screenlock.Find(dirRunner{dir, hook}, func(k string) string {
		return map[string]string{"XDG_CONFIG_HOME": conf}[k]
	}, wayland)
	if !ok {
		t.Fatalf("%s not found", name)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", l.SuspendCommand(filepath.Join(dir, "systemctl"), "suspend"))
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
	_ = cmd.Run()
	data, _ := os.ReadFile(log)
	return string(data)
}

type dirRunner struct {
	dir  string
	hook bool
}

func (d dirRunner) LookPath(name string) (string, error) {
	path := filepath.Join(d.dir, name)
	_, err := os.Stat(path)
	return path, err
}

func (d dirRunner) Run(string, ...string) (string, error) {
	if d.hook {
		return "", errors.New("usage: slock [-v] [cmd [arg ...]]")
	}
	return "", errors.New("usage: slock [-v]")
}

func TestAlreadyLockedSuspendsOnly(t *testing.T) {
	t.Parallel()
	l, ok := screenlock.Find(paths{"swaylock"}, func(string) string { return "" }, true)
	if !ok {
		t.Fatal("not found")
	}
	want := `pgrep -x -U "$(id -u)" swaylock >/dev/null`
	if got := l.SuspendCommand("systemctl", "suspend"); !strings.HasPrefix(got, "if "+want+"; then exec systemctl suspend; fi; ") {
		t.Errorf("suspend command = %q", got)
	}
	if got := l.LockCommand(); got != want+" || exec '/opt/my bin/swaylock' -f -c 000000" {
		t.Errorf("lock command = %q", got)
	}
}
