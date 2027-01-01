package colorscheme_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"conf/internal/backends/colorscheme"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// gsettingsDesktopFake emulates the XApp and Pantheon color-scheme keys, mirrored by the portal.
type gsettingsDesktopFake struct {
	schema, value, schedule string
	locked                  bool
}

func (f *gsettingsDesktopFake) LookPath(name string) (string, error) { return name, nil }

func (f *gsettingsDesktopFake) Run(name string, args ...string) (string, error) {
	if name == "busctl" {
		n := "0"
		switch f.value {
		case "prefer-dark":
			n = "1"
		case "prefer-light":
			n = "2"
		}
		return `{"type":"v","data":[{"type":"u","data":` + n + `}]}`, nil
	}
	switch args[0] {
	case "list-schemas":
		return f.schema + "\n", nil
	case "list-keys":
		return "color-scheme\n", nil
	case "get":
		if args[1] != f.schema {
			break
		}
		if args[2] == "prefer-dark-schedule" {
			return "'" + f.schedule + "'\n", nil
		}
		return "'" + f.value + "'\n", nil
	case "set":
		if args[1] != f.schema {
			break
		}
		if !f.locked {
			f.value = args[3]
		}
		return "", nil
	}
	return "", errors.New("unexpected command: " + strings.Join(args, " "))
}

func TestDesktopColorSchemes(t *testing.T) {
	t.Parallel()
	type factory = func(execx.Runner, func(string) string, func(time.Duration)) registry.Factory[domain.ColorScheme]
	for _, tc := range []struct {
		name, desktop, schema, none, schedule, warning string
		factory                                        factory
	}{
		{name: "xapp", desktop: "X-Cinnamon", schema: "org.x.apps.portal", none: "default", factory: colorscheme.XappFactoryWithEnv},
		{name: "xapp", desktop: "MATE", schema: "org.x.apps.portal", none: "default", factory: colorscheme.XappFactoryWithEnv},
		{name: "pantheon", desktop: "Pantheon", schema: "io.elementary.settings-daemon.prefers-color-scheme", none: "no-preference", schedule: "disabled", factory: colorscheme.PantheonFactoryWithEnv},
		{name: "pantheon", desktop: "Pantheon", schema: "io.elementary.settings-daemon.prefers-color-scheme", none: "no-preference", schedule: "manual", warning: "schedule", factory: colorscheme.PantheonFactoryWithEnv},
	} {
		t.Run(tc.desktop+tc.schedule, func(t *testing.T) {
			t.Parallel()
			f := &gsettingsDesktopFake{schema: tc.schema, value: tc.none, schedule: tc.schedule}
			env := envOf("XDG_CURRENT_DESKTOP", tc.desktop, "DISPLAY", ":0")
			fac := tc.factory(f, env, func(time.Duration) {})
			if res := fac.Probe(); !res.OK || fac.Name != tc.name {
				t.Fatalf("%s: probe = %+v", fac.Name, res)
			}
			if res := tc.factory(f, gnome, nil).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on GNOME = %+v", res)
			}
			b, err := fac.New()
			if err != nil {
				t.Fatal(err)
			}
			for _, pref := range []domain.ColorSchemePreference{dark, light, def} {
				st, err := b.SetColorScheme(pref)
				if err != nil || st.Scheme != pref || st.Portal != pref || st.Backend != tc.name {
					t.Fatalf("SetColorScheme(%s) = %+v, %v", pref, st, err)
				}
				if got := strings.Join(st.Warnings, "\n"); !strings.Contains(got, tc.warning) || (tc.warning == "") != (got == "") {
					t.Fatalf("warnings = %q, want %q", got, tc.warning)
				}
			}
			if f.value != tc.none {
				t.Fatalf("default stored as %q, want %q", f.value, tc.none)
			}
			if _, err := b.SetColorScheme("sepia"); err == nil {
				t.Fatal("accepted an unknown scheme")
			}
			f.locked = true
			if _, err := b.SetColorScheme(dark); err == nil {
				t.Fatal("reported success for an ignored write")
			}
		})
	}
}
