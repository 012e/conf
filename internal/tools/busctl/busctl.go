// Package busctl calls D-Bus methods through systemd's busctl CLI.
package busctl

import (
	"slices"
	"strings"

	"conf/internal/execx"
	"conf/internal/registry"
)

// Tool is the busctl executable name.
const Tool = "busctl"

// Object is a D-Bus interface on one system bus object.
type Object struct {
	r       execx.Runner
	service string
	path    string
	iface   string
}

// System returns the interface iface of a system bus object.
func System(r execx.Runner, service, path, iface string) Object {
	return Object{r: r, service: service, path: path, iface: iface}
}

// Probe passes when busctl is installed.
func Probe(r execx.Runner) registry.ProbeResult {
	if ok, _ := execx.HasCommand(r, Tool); !ok {
		return registry.Missing(Tool)
	}
	return registry.OK("busctl available")
}

// args builds a busctl command line for verb ("call" or "get-property").
func (o Object) args(verb string, in []string) []string {
	var args []string
	// busctl would read a negative number as an option.
	if slices.ContainsFunc(in, func(a string) bool { return strings.HasPrefix(a, "-") }) {
		args = append(args, "--")
	}
	return append(append(args, verb, o.service, o.path, o.iface), in...)
}

// Properties reads properties in busctl's text format, one "signature value" line each.
func (o Object) Properties(names ...string) (string, error) {
	return o.r.Run(Tool, o.args("get-property", names)...)
}

// Call invokes method and discards the reply. Args are a D-Bus signature followed by its values.
func (o Object) Call(method string, args ...string) error {
	_, err := o.r.Run(Tool, o.args("call", append([]string{method}, args...))...)
	return err
}
