package idle_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// gsettingsStore emulates gsettings with keys addressed as "schema key".
type gsettingsStore struct {
	values map[string]string
	writes []string
	err    error
}

func (f *gsettingsStore) LookPath(name string) (string, error) { return name, nil }

func (f *gsettingsStore) Run(_ string, args ...string) (string, error) {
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
		return "", errors.New("no such key: " + args[1] + " " + args[2])
	case "set":
		if f.err != nil {
			return "", f.err
		}
		f.writes = append(f.writes, args[2]+"="+args[3])
		f.values[args[1]+" "+args[2]] = args[3]
		return "", nil
	}
	return "", errors.New("unexpected command: " + strings.Join(args, " "))
}

type gsettingsIdleFactory = func(execx.Runner, func(string) string) registry.Factory[domain.IdleTimer]

func gsettingsSleepStore(schema, timeout, action, actionValue string) *gsettingsStore {
	f := &gsettingsStore{values: map[string]string{}}
	for _, source := range []string{"ac", "battery"} {
		f.values[schema+" "+strings.ReplaceAll(timeout, "*", source)] = "600"
		f.values[schema+" "+strings.ReplaceAll(action, "*", source)] = actionValue
	}
	return f
}

func TestDesktopSleep(t *testing.T) {
	t.Parallel()
	const csd = "org.cinnamon.settings-daemon.plugins.power"
	const unity = "com.canonical.unity.settings-daemon.plugins.power"
	const gnome = "org.gnome.settings-daemon.plugins.power"
	for _, tc := range []struct {
		name, desktop, wayland, schema, timeout, action string
		factory                                         gsettingsIdleFactory
		initial                                         string // action while sleep is on
		on                                              int    // status of initial
		off, reenable                                   []string
	}{
		{
			name: "cinnamon", desktop: "X-Cinnamon", schema: csd, timeout: "sleep-inactive-*-timeout", action: "sleep-inactive-*-type",
			factory: idle.CinnamonSleepFactoryWithEnv, initial: "'hibernate'", on: 600,
			off:      []string{"sleep-inactive-ac-timeout=0"},
			reenable: []string{"sleep-inactive-ac-timeout=900"},
		},
		{
			name: "mate", desktop: "MATE", schema: "org.mate.power-manager", timeout: "sleep-computer-*", action: "action-sleep-type-*",
			factory: idle.MateSleepFactoryWithEnv, initial: "'nothing'", on: 0,
			off:      []string{"sleep-computer-ac=0"},
			reenable: []string{"sleep-computer-ac=900", "action-sleep-type-ac=suspend"},
		},
		{
			name: "unity", desktop: "Unity:Unity7:ubuntu", schema: unity, timeout: "sleep-inactive-*-timeout", action: "sleep-inactive-*-type",
			factory: idle.UnitySleepFactoryWithEnv, initial: "'suspend'", on: 600,
			off:      []string{"sleep-inactive-ac-type=nothing"},
			reenable: []string{"sleep-inactive-ac-timeout=900", "sleep-inactive-ac-type=suspend"},
		},
		{
			name: "gsettings", desktop: "Pantheon", schema: gnome, timeout: "sleep-inactive-*-timeout", action: "sleep-inactive-*-type",
			factory: idle.GsettingsSleepFactoryWithEnv, initial: "'hibernate'", on: 600,
			off:      []string{"sleep-inactive-ac-type=nothing"},
			reenable: []string{"sleep-inactive-ac-timeout=900", "sleep-inactive-ac-type=suspend"},
		},
		{
			name: "gsettings", desktop: "Budgie:GNOME", wayland: "wayland-0", schema: gnome, timeout: "sleep-inactive-*-timeout", action: "sleep-inactive-*-type",
			factory: idle.GsettingsSleepFactoryWithEnv, initial: "'hibernate'", on: 0,
			off:      []string{"sleep-inactive-ac-type=nothing"},
			reenable: []string{"sleep-inactive-ac-timeout=900", "sleep-inactive-ac-type=suspend"},
		},
	} {
		t.Run(tc.desktop, func(t *testing.T) {
			t.Parallel()
			f := gsettingsSleepStore(tc.schema, tc.timeout, tc.action, tc.initial)
			env := envOf("XDG_CURRENT_DESKTOP", tc.desktop, "WAYLAND_DISPLAY", tc.wayland)
			fac := tc.factory(f, env)
			if res := fac.Probe(); !res.OK || fac.Name != tc.name {
				t.Fatalf("%s: probe = %+v", fac.Name, res)
			}
			if res := tc.factory(f, envOf("XDG_CURRENT_DESKTOP", "KDE")).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on KDE = %+v", res)
			}
			b := mustNew(t, fac)
			st, err := b.Status()
			assertTimeouts(t, st, err, tc.on, tc.on)
			if st.Backend != tc.name {
				t.Fatalf("backend = %q", st.Backend)
			}

			st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(0)})
			assertTimeouts(t, st, err, 0, tc.on)
			if !slices.Equal(f.writes, tc.off) {
				t.Fatalf("disable writes = %v, want %v", f.writes, tc.off)
			}
			f.writes = nil
			st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(900)})
			assertTimeouts(t, st, err, 900, tc.on)
			if !slices.Equal(f.writes, tc.reenable) {
				t.Fatalf("enable writes = %v, want %v", f.writes, tc.reenable)
			}

			if _, err := b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(-1)}); err == nil {
				t.Fatal("accepted a negative timeout")
			}
			f.err = errors.New("boom")
			if _, err := b.SetTimeouts(both(60)); err == nil {
				t.Fatal("reported success for a failed write")
			}
		})
	}
}

func TestDesktopScreenOff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop, schema string
		factory               gsettingsIdleFactory
	}{
		{"cinnamon", "X-Cinnamon", "org.cinnamon.settings-daemon.plugins.power", idle.CinnamonScreenOffFactoryWithEnv},
		{"mate", "MATE", "org.mate.power-manager", idle.MateScreenOffFactoryWithEnv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &gsettingsStore{values: map[string]string{
				tc.schema + " sleep-display-ac": "1800", tc.schema + " sleep-display-battery": "600",
			}}
			fac := tc.factory(f, envOf("XDG_CURRENT_DESKTOP", tc.desktop))
			if res := fac.Probe(); !res.OK || fac.Name != tc.name {
				t.Fatalf("%s: probe = %+v", fac.Name, res)
			}
			b := mustNew(t, fac)
			st, err := b.Status()
			assertTimeouts(t, st, err, 1800, 600)
			st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{BatterySec: new(0)})
			assertTimeouts(t, st, err, 1800, 0)
			st, err = b.SetTimeouts(both(300))
			assertTimeouts(t, st, err, 300, 300)
			f.err = errors.New("boom")
			if _, err := b.SetTimeouts(both(60)); err == nil {
				t.Fatal("reported success for a failed write")
			}
		})
	}
}

func TestSharedIdleDelayDesktops(t *testing.T) {
	t.Parallel()
	f := &gsettingsStore{values: map[string]string{"org.gnome.desktop.session idle-delay": "uint32 300"}}
	for _, d := range []string{"Unity:Unity7:ubuntu", "Pantheon", "Budgie:GNOME"} {
		if res := idle.GsettingsScreenOffFactoryWithEnv(f, envOf("XDG_CURRENT_DESKTOP", d)).Probe(); !res.OK {
			t.Errorf("%s: probe = %+v", d, res)
		}
	}
}
