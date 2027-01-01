package colorscheme

import (
	"fmt"
	"os"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
	"conf/internal/tools/xfconf"
)

var (
	xfceColors = gsettingsSchema{"xfce", gnomeInterfaceSchema, gnomeColors.values}
	mateColors = gsettingsSchema{"mate", gnomeInterfaceSchema, gnomeColors.values}
	lxdeColors = gsettingsSchema{"lxde", gnomeInterfaceSchema, gnomeColors.values}
)

// XfceFactory returns the color-scheme factory for Xfce.
func XfceFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return XfceFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// XfceFactoryWithEnv is XfceFactory with a custom environment lookup and portal poll delay.
func XfceFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	f := gsettingsFactory(r, sleep, xfceColors, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "XFCE") {
			return registry.OtherDesktop("not an Xfce session")
		}
		return registry.OK("")
	})
	newBase := f.New
	f.New = func() (domain.ColorScheme, error) {
		base, err := newBase()
		if err != nil {
			return nil, err
		}
		return &xfceScheme{ColorScheme: base, gs: gsettings.New(r), r: r}, nil
	}
	return f
}

// MateFactory returns the color-scheme factory for MATE.
func MateFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return MateFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// MateFactoryWithEnv is MateFactory with a custom environment lookup and portal poll delay.
func MateFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	f := gsettingsFactory(r, sleep, mateColors, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "MATE") {
			return registry.OtherDesktop("not a MATE desktop session")
		}
		return registry.OK("")
	})
	newBase := f.New
	f.New = func() (domain.ColorScheme, error) {
		base, err := newBase()
		if err != nil {
			return nil, err
		}
		return &withXapp{ColorScheme: base, gs: gsettings.New(r)}, nil
	}
	return f
}

// LxdeFactory returns the color-scheme factory for LXDE, whose portal reads GNOME's key.
func LxdeFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return LxdeFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// LxdeFactoryWithEnv is LxdeFactory with a custom environment lookup and portal poll delay.
func LxdeFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return gsettingsFactory(r, sleep, lxdeColors, 110, func() registry.ProbeResult {
		if !desktop.Is(getenv, "LXDE") {
			return registry.OtherDesktop("not an LXDE session")
		}
		return registry.OK("")
	})
}

// withXapp also writes XApp's key. Xfce and MATE use the GTK portal, which reads GNOME's
// key, or the XApp portal, depending on the distribution.
type withXapp struct {
	domain.ColorScheme
	gs gsettings.Client
}

func (b *withXapp) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	if value, ok := xappColors.values[pref]; ok && b.gs.Probe(xappColors.schema).OK {
		found, err := b.gs.HasKey(xappColors.schema, colorSchemeKey)
		if err != nil {
			return domain.ColorSchemeState{}, err
		}
		if found {
			if err := b.gs.Set(xappColors.schema, colorSchemeKey, value); err != nil {
				return domain.ColorSchemeState{}, err
			}
		}
	}
	return b.ColorScheme.SetColorScheme(pref)
}

// xfceScheme also reports a GTK theme that contradicts the color scheme.
type xfceScheme struct {
	withXapp
	r execx.Runner
}

func (b *xfceScheme) GetColorScheme() (domain.ColorSchemeState, error) {
	st, err := b.ColorScheme.GetColorScheme()
	if err == nil {
		b.checkTheme(&st)
	}
	return st, err
}

func (b *xfceScheme) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	st, err := b.withXapp.SetColorScheme(pref)
	if err == nil {
		b.checkTheme(&st)
	}
	return st, err
}

// checkTheme warns because GTK 3 apps follow the theme, not the color scheme.
func (b *xfceScheme) checkTheme(st *domain.ColorSchemeState) {
	if st.Scheme == domain.ColorSchemeDefault || !xfconf.Probe(b.r).OK {
		return
	}
	theme, err := xfconf.New(b.r).String("xsettings", "/Net/ThemeName", "")
	if err != nil || theme == "" {
		return
	}
	dark := strings.Contains(strings.ToLower(theme), "dark")
	if dark != (st.Scheme == domain.ColorSchemeDark) {
		st.Warnings = append(st.Warnings, fmt.Sprintf("GTK 3 apps follow the theme %q; change it in Appearance settings to match", theme))
	}
}
