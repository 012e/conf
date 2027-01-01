package session_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"conf/internal/backends/session"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// gsettingsSessionFake emulates gsettings with keys addressed as "schema key".
type gsettingsSessionFake struct {
	values map[string]string
	locked bool
	err    error
}

func (f *gsettingsSessionFake) LookPath(name string) (string, error) { return name, nil }

func (f *gsettingsSessionFake) Run(_ string, args ...string) (string, error) {
	switch args[0] {
	case "list-schemas":
		var out []string
		for k := range f.values {
			schema, _, _ := strings.Cut(k, " ")
			out = append(out, schema)
		}
		return strings.Join(out, "\n"), nil
	case "get":
		if v, ok := f.values[args[1]+" "+args[2]]; ok {
			return v + "\n", nil
		}
	case "set":
		if f.err != nil {
			return "", f.err
		}
		if !f.locked {
			f.values[args[1]+" "+args[2]] = args[3]
		}
		return "", nil
	}
	return "", errors.New("unexpected command: " + strings.Join(args, " "))
}

func TestGsettingsScreensavers(t *testing.T) {
	t.Parallel()
	const (
		cinnamonDelay = "org.cinnamon.desktop.session idle-delay"
		mateDelay     = "org.mate.session idle-delay"
		mateSwitch    = "org.mate.screensaver idle-activation-enabled"
	)
	for _, tc := range []struct {
		name, desktop string
		factory       func(execx.Runner, func(string) string) registry.Factory[domain.Session]
		values        map[string]string
		start         int               // seconds reported at first
		off           map[string]string // stored after turning off
		restored      int               // seconds after turning on again
	}{
		{
			name: "cinnamon", desktop: "X-Cinnamon", factory: session.CinnamonFactoryWithEnv,
			values: map[string]string{cinnamonDelay: "uint32 300"},
			start:  300, off: map[string]string{cinnamonDelay: "0"}, restored: 900,
		},
		{
			name: "mate", desktop: "MATE", factory: session.MateFactoryWithEnv,
			values: map[string]string{mateDelay: "10", mateSwitch: "true"},
			start:  600, off: map[string]string{mateDelay: "10", mateSwitch: "false"}, restored: 600,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &gsettingsSessionFake{values: tc.values}
			env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop}[k] }
			fac := tc.factory(f, env)
			if res := fac.Probe(); !res.OK || fac.Name != tc.name {
				t.Fatalf("%s: probe = %+v", fac.Name, res)
			}
			if res := tc.factory(f, func(string) string { return "GNOME" }).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on GNOME = %+v", res)
			}
			b, err := fac.New()
			if err != nil {
				t.Fatal(err)
			}
			check := func(st domain.SessionState, err error, sec int) {
				t.Helper()
				want := domain.SessionState{Backend: tc.name, ScreenSaver: sec > 0, ScreenSaverSec: sec}
				if err != nil || !reflect.DeepEqual(st, want) {
					t.Fatalf("state = %+v, %v; want %+v", st, err, want)
				}
			}
			st, err := b.Status()
			check(st, err, tc.start)
			st, err = b.SetScreenSaver("toggle")
			check(st, err, 0)
			for k, v := range tc.off {
				if f.values[k] != v {
					t.Fatalf("%s = %q, want %q", k, f.values[k], v)
				}
			}
			st, err = b.SetScreenSaver("on")
			check(st, err, tc.restored)
			st, err = b.SetScreenSaverTimeout(120)
			check(st, err, 120)
			st, err = b.SetScreenSaverTimeout(0)
			check(st, err, 0)

			if _, err := b.SetScreenSaverTimeout(-1); err == nil {
				t.Fatal("accepted a negative timeout")
			}
			if _, err := b.SetScreenSaver("maybe"); err == nil {
				t.Fatal("accepted an unknown mode")
			}
			if tc.name == "mate" {
				if _, err := b.SetScreenSaverTimeout(90); err == nil || !strings.HasPrefix(err.Error(), "invalid argument") {
					t.Fatalf("90 seconds: %v", err)
				}
			}
			f.err = errors.New("boom")
			if _, err := b.SetScreenSaverTimeout(60); err == nil {
				t.Fatal("reported success for a failed write")
			}
		})
	}
}
