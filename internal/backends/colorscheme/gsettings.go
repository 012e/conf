// Package colorscheme implements backends for the preferred light or dark appearance.
package colorscheme

import (
	"fmt"
	"os"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const gnomeInterfaceSchema = "org.gnome.desktop.interface"

// gsettingsSchema describes one color-scheme key.
type gsettingsSchema struct {
	name   string // backend name
	schema string
	values map[domain.ColorSchemePreference]string
}

var (
	gnomeColors = gsettingsSchema{gsettings.Tool, gnomeInterfaceSchema, map[domain.ColorSchemePreference]string{
		domain.ColorSchemeDefault: "default",
		domain.ColorSchemeDark:    "prefer-dark",
		domain.ColorSchemeLight:   "prefer-light",
	}}
	// XApp's key backs the portal of Cinnamon and MATE.
	xappColors     = gsettingsSchema{"xapp", "org.x.apps.portal", gnomeColors.values}
	pantheonColors = gsettingsSchema{"pantheon", "io.elementary.settings-daemon.prefers-color-scheme", map[domain.ColorSchemePreference]string{
		domain.ColorSchemeDefault: "no-preference",
		domain.ColorSchemeDark:    "prefer-dark",
		domain.ColorSchemeLight:   "prefer-light",
	}}
)

// GsettingsFactory returns the backend for GNOME's color-scheme key, which also
// serves window managers and compositors that have no appearance settings of their own.
func GsettingsFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return GsettingsFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// GsettingsFactoryWithEnv is GsettingsFactory with a custom environment lookup and portal poll delay.
func GsettingsFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return gsettingsFactory(r, sleep, gnomeColors, 100, func() registry.ProbeResult {
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return registry.NotApplicable("not in a graphical session")
		}
		if desktop.Is(getenv, "KDE", "XFCE", "X-Cinnamon", "Cinnamon", "MATE", "LXQt", "LXDE",
			"COSMIC", "Pantheon", "Deepin", "DDE", "Enlightenment") {
			return registry.NotApplicable("this desktop manages its own color scheme")
		}
		return registry.OK("")
	})
}

// XappFactory returns the color-scheme factory for Cinnamon and MATE.
func XappFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return XappFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// XappFactoryWithEnv is XappFactory with a custom environment lookup and portal poll delay.
func XappFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return gsettingsFactory(r, sleep, xappColors, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "X-Cinnamon", "Cinnamon", "MATE") {
			return registry.OtherDesktop("not a Cinnamon or MATE desktop session")
		}
		return registry.OK("")
	})
}

// PantheonFactory returns the color-scheme factory for Pantheon's dark style.
func PantheonFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return PantheonFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// PantheonFactoryWithEnv is PantheonFactory with a custom environment lookup and portal poll delay.
func PantheonFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return gsettingsFactory(r, sleep, pantheonColors, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "Pantheon") {
			return registry.OtherDesktop("not a Pantheon desktop session")
		}
		return registry.OK("")
	})
}

// gsettingsFactory probes the key once session accepts the environment.
func gsettingsFactory(r execx.Runner, sleep func(time.Duration), s gsettingsSchema, priority int, session func() registry.ProbeResult) registry.Factory[domain.ColorScheme] {
	gs := gsettings.New(r)
	return registry.Factory[domain.ColorScheme]{
		Name:     s.name,
		Priority: priority,
		Probe: func() registry.ProbeResult {
			if res := session(); !res.OK {
				return res
			}
			if res := gs.Probe(s.schema); !res.OK {
				return res
			}
			found, err := gs.HasKey(s.schema, colorSchemeKey)
			if err != nil {
				return registry.Fail("gsettings unavailable: " + err.Error())
			}
			if !found {
				return registry.NotApplicable(s.schema + " has no " + colorSchemeKey + " key")
			}
			return registry.OK("color-scheme key available")
		},
		New: func() (domain.ColorScheme, error) {
			return &gsettingsBackend{gs: gs, portal: portal{r: r, sleep: sleep}, s: s}, nil
		},
	}
}

type gsettingsBackend struct {
	gs     gsettings.Client
	portal portal
	s      gsettingsSchema
}

func (b *gsettingsBackend) GetColorScheme() (domain.ColorSchemeState, error) {
	return b.state(1)
}

func (b *gsettingsBackend) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	value, ok := b.s.values[pref]
	if !ok {
		return domain.ColorSchemeState{}, fmt.Errorf("invalid argument: unknown color scheme %q", pref)
	}
	if err := b.gs.Set(b.s.schema, colorSchemeKey, value); err != nil {
		return domain.ColorSchemeState{}, err
	}
	got, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	if got != pref {
		return domain.ColorSchemeState{}, fmt.Errorf("color scheme is still %s after setting %s", got, pref)
	}
	return b.state(pollAttempts)
}

func (b *gsettingsBackend) state(attempts int) (domain.ColorSchemeState, error) {
	scheme, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	st := domain.ColorSchemeState{Backend: b.s.name, Scheme: scheme}
	b.portal.check(&st, attempts)
	if b.s.name == pantheonColors.name {
		schedule, err := b.gs.String(b.s.schema, "prefer-dark-schedule")
		if err != nil {
			return domain.ColorSchemeState{}, err
		}
		if schedule != "disabled" {
			st.Warnings = append(st.Warnings, "the dark style schedule is on and can replace this color scheme later")
		}
	}
	return st, nil
}

func (b *gsettingsBackend) scheme() (domain.ColorSchemePreference, error) {
	value, err := b.gs.String(b.s.schema, colorSchemeKey)
	if err != nil {
		return "", err
	}
	for pref, v := range b.s.values {
		if v == value {
			return pref, nil
		}
	}
	return "", fmt.Errorf("unknown %s value %q", colorSchemeKey, value)
}
