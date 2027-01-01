// Package idleservicetest fakes the systemd user manager for tests of idle services.
package idleservicetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Systemd is an execx.Runner that emulates `systemctl --user` and records every command.
type Systemd struct {
	Missing map[string]bool
	// Fail makes the named systemctl verb or command fail.
	Fail map[string]bool
	// Crash makes restarted services exit right away.
	Crash bool
	// NoManager means the user manager does not answer.
	NoManager     bool
	SessionTarget bool
	Enabled       map[string]bool
	Active        map[string]bool
	// Procs is the pgrep output by process name; Output answers other commands.
	Procs  map[string]string
	Output map[string]string
	Calls  []string
}

// New returns a fake with a working user manager.
func New() *Systemd {
	return &Systemd{
		Missing: map[string]bool{}, Fail: map[string]bool{},
		Enabled: map[string]bool{}, Active: map[string]bool{},
		Procs: map[string]string{}, Output: map[string]string{},
	}
}

// LookPath finds every program that is not listed as missing.
func (f *Systemd) LookPath(name string) (string, error) {
	if f.Missing[name] {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

// Run records the command and emulates it.
func (f *Systemd) Run(name string, args ...string) (string, error) {
	f.Calls = append(f.Calls, name+" "+strings.Join(args, " "))
	if f.Fail[name] {
		return "", errors.New(name + " failed")
	}
	switch name {
	case "systemctl":
		return f.systemctl(args[1:])
	case "pgrep":
		if out, ok := f.Procs[args[len(args)-1]]; ok {
			return out, nil
		}
		return "", errors.New("exit status 1")
	}
	return f.Output[name], nil
}

func (f *Systemd) systemctl(args []string) (string, error) {
	verb, unit := args[0], args[len(args)-1]
	if f.NoManager || f.Fail[verb] {
		return "", errors.New(verb + " failed")
	}
	switch verb {
	case "show":
		if unit == "--property=Version" {
			return "Version=259\n", nil
		}
		props := map[string]string{"ActiveState": "inactive", "SubState": "dead", "UnitFileState": "disabled", "Result": "success", "ExecMainStatus": "0", "MainPID": "0"}
		if f.Enabled[unit] {
			props["UnitFileState"] = "enabled"
		}
		if f.Active[unit] {
			props["ActiveState"], props["SubState"], props["MainPID"] = "active", "running", "100"
		}
		if f.Crash && !f.Active[unit] {
			props["ActiveState"], props["SubState"], props["Result"], props["ExecMainStatus"] = "activating", "auto-restart", "exit-code", "1"
		}
		if unit == "graphical-session.target" && f.SessionTarget {
			props["ActiveState"] = "active"
		}
		var out strings.Builder
		for key := range strings.SplitSeq(strings.TrimPrefix(args[1], "--property="), ",") {
			fmt.Fprintf(&out, "%s=%s\n", key, props[key])
		}
		return out.String(), nil
	case "enable":
		f.Enabled[unit] = true
	case "disable":
		f.Enabled[unit] = false
		if slices.Contains(args, "--now") {
			f.Active[unit] = false
		}
	case "restart":
		f.Active[unit] = !f.Crash
	case "stop":
		f.Active[unit] = false
	}
	return "", nil
}
