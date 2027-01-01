// Package xfconftest is a stateful stand-in for xfconf-query, for backend tests.
package xfconftest

import (
	"errors"
	"slices"
	"strings"
)

// Runner answers xfconf-query from Props and busctl NameHasOwner from Owners.
// Other commands are looked up by their joined command line in Output.
type Runner struct {
	// Props maps "channel property" to its values. Arrays have more than one.
	Props map[string][]string
	// Owners lists the owned session bus names.
	Owners []string
	// Output maps other command lines to their output.
	Output map[string]string
	// Fail maps a command line prefix to the error it returns.
	Fail map[string]error
	// Missing lists programs that are not installed.
	Missing []string
	// Calls records every command line.
	Calls []string
}

// LookPath implements execx.Runner.
func (r *Runner) LookPath(name string) (string, error) {
	if slices.Contains(r.Missing, name) {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

// Run implements execx.Runner.
func (r *Runner) Run(name string, args ...string) (string, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	r.Calls = append(r.Calls, line)
	for prefix, err := range r.Fail {
		if strings.HasPrefix(line, prefix) {
			return "", err
		}
	}
	switch {
	case name == "xfconf-query":
		return r.xfconf(args)
	case name == "busctl" && strings.Contains(line, " NameHasOwner "):
		if slices.Contains(r.Owners, args[len(args)-1]) {
			return `{"type":"b","data":[true]}`, nil
		}
		return `{"type":"b","data":[false]}`, nil
	}
	return r.Output[line], nil
}

func (r *Runner) xfconf(args []string) (string, error) {
	channel := args[1]
	if args[2] == "-l" {
		var names []string
		for key := range r.Props {
			if c, p, _ := strings.Cut(key, " "); c == channel {
				names = append(names, p)
			}
		}
		slices.Sort(names)
		return strings.Join(names, "\n") + "\n", nil
	}
	key := channel + " " + args[3]
	if len(args) == 4 {
		values, ok := r.Props[key]
		if !ok {
			return "", errors.New("property does not exist")
		}
		if len(values) == 1 {
			return values[0] + "\n", nil
		}
		return "Value is an array:\n\n" + strings.Join(values, "\n") + "\n", nil
	}
	var values []string
	for _, a := range args[4:] {
		if v, ok := strings.CutPrefix(a, "--set="); ok {
			values = append(values, v)
		}
	}
	if r.Props == nil {
		r.Props = map[string][]string{}
	}
	r.Props[key] = values
	return "", nil
}
