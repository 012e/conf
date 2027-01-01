// Package busctl calls D-Bus methods through systemd's busctl CLI.
package busctl

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"conf/internal/execx"
	"conf/internal/registry"
)

// Tool is the busctl executable name.
const Tool = "busctl"

// Object is a D-Bus interface on one bus object.
type Object struct {
	r       execx.Runner
	user    bool
	service string
	path    string
	iface   string
}

// User returns the interface iface of a session bus object.
func User(r execx.Runner, service, path, iface string) Object {
	return Object{r: r, user: true, service: service, path: path, iface: iface}
}

// System returns the interface iface of a system bus object.
func System(r execx.Runner, service, path, iface string) Object {
	return Object{r: r, service: service, path: path, iface: iface}
}

// HasOwner reports whether a program owns name on the session bus. Unlike calling a
// method on name, it never starts the program through D-Bus activation.
func HasOwner(r execx.Runner, name string) (bool, error) {
	var owned bool
	err := User(r, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus").
		Query(&owned, "NameHasOwner", "s", name)
	return owned, err
}

// EmitUser broadcasts a session bus signal. Args are a D-Bus signature followed by its values.
func EmitUser(r execx.Runner, path, iface, signal string, args ...string) error {
	_, err := r.Run(Tool, append([]string{"--user", "emit", path, iface, signal}, args...)...)
	return err
}

// Probe passes when busctl is installed.
func Probe(r execx.Runner) registry.ProbeResult {
	if ok, _ := execx.HasCommand(r, Tool); !ok {
		return registry.Missing(Tool)
	}
	return registry.OK("busctl available")
}

// args builds a busctl command line for verb ("call", "get-property" or "set-property")
// with extra global flags.
func (o Object) args(verb string, in []string, flags ...string) []string {
	var args []string
	if o.user {
		args = append(args, "--user")
	}
	args = append(args, flags...)
	// busctl would read a negative number as an option.
	if slices.ContainsFunc(in, func(a string) bool { return strings.HasPrefix(a, "-") }) {
		args = append(args, "--")
	}
	return append(append(args, verb, o.service, o.path, o.iface), in...)
}

func (o Object) call(method string, in []string, flags ...string) []string {
	return o.args("call", append([]string{method}, in...), flags...)
}

// Properties reads properties in busctl's text format, one "signature value" line each.
func (o Object) Properties(names ...string) (string, error) {
	return o.r.Run(Tool, o.args("get-property", names)...)
}

// Get decodes the value of a property into dst. Structs decode as arrays.
func (o Object) Get(dst any, name string) error {
	var reply struct {
		Data json.RawMessage `json:"data"`
	}
	if err := execx.RunJSON(o.r, &reply, Tool, o.args("get-property", []string{name}, "--json=short")...); err != nil {
		return err
	}
	if err := json.Unmarshal(reply.Data, dst); err != nil {
		return fmt.Errorf("decode %s.%s: %w", o.iface, name, err)
	}
	return nil
}

// Set writes a property. Args are a D-Bus signature followed by its values.
func (o Object) Set(name string, args ...string) error {
	_, err := o.r.Run(Tool, o.args("set-property", append([]string{name}, args...))...)
	return err
}

// Call invokes method and discards the reply. Args are a D-Bus signature followed by its values.
func (o Object) Call(method string, args ...string) error {
	_, err := o.r.Run(Tool, o.call(method, args)...)
	return err
}

// Reply invokes method and returns every reply value.
func (o Object) Reply(method string, args ...string) ([]json.RawMessage, error) {
	var reply struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := execx.RunJSON(o.r, &reply, Tool, o.call(method, args, "--json=short")...); err != nil {
		return nil, err
	}
	return reply.Data, nil
}

// Query invokes method and decodes the first reply value into dst.
// A variant decodes as an object with "type" and "data" fields.
func (o Object) Query(dst any, method string, args ...string) error {
	data, err := o.Reply(method, args...)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("%s.%s returned no value", o.iface, method)
	}
	if err := json.Unmarshal(data[0], dst); err != nil {
		return fmt.Errorf("decode %s.%s reply: %w", o.iface, method, err)
	}
	return nil
}
