// Package dde locates the session services of the Deepin Desktop Environment, which
// version 23 renamed from com.deepin.* to org.deepin.dde.*.
package dde

import (
	"fmt"

	"conf/internal/desktop"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

// Service identifies one DDE session service.
type Service int

// The services used by conf.
const (
	Appearance Service = iota
	Power
	Display
	Notification
)

type busName struct{ name, path string }

// names lists each service's current bus name first, then Deepin 20's.
var names = map[Service][]busName{
	Appearance: {
		{"org.deepin.dde.Appearance1", "/org/deepin/dde/Appearance1"},
		{"com.deepin.daemon.Appearance", "/com/deepin/daemon/Appearance"},
	},
	Power: {
		{"org.deepin.dde.Power1", "/org/deepin/dde/Power1"},
		{"com.deepin.daemon.Power", "/com/deepin/daemon/Power"},
	},
	Display: {
		{"org.deepin.dde.Display1", "/org/deepin/dde/Display1"},
		{"com.deepin.daemon.Display", "/com/deepin/daemon/Display"},
	},
	// Deepin 20's notification service has a different API.
	Notification: {
		{"org.deepin.dde.Notification1", "/org/deepin/dde/Notification1"},
	},
}

// Endpoint is a running DDE service: its main interface, which is named like the service.
type Endpoint struct {
	busctl.Object

	Name string
}

// Find returns the running endpoint of s.
func Find(r execx.Runner, s Service) (Endpoint, error) {
	for _, n := range names[s] {
		owned, err := busctl.HasOwner(r, n.name)
		if err != nil {
			return Endpoint{}, err
		}
		if owned {
			return Endpoint{Object: busctl.User(r, n.name, n.path, n.name), Name: n.name}, nil
		}
	}
	return Endpoint{}, fmt.Errorf("%s is not running", names[s][0].name)
}

// Probe passes in a Deepin session where s is running.
func Probe(r execx.Runner, getenv desktop.Getenv, s Service) registry.ProbeResult {
	if !desktop.Is(getenv, "DDE", "Deepin") {
		return registry.OtherDesktop("not a Deepin session")
	}
	if res := busctl.Probe(r); !res.OK {
		return res
	}
	if _, err := Find(r, s); err != nil {
		return registry.Unreachable("dde", err.Error())
	}
	return registry.OK("Deepin session")
}
