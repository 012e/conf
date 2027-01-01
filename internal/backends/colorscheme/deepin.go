package colorscheme

import (
	"fmt"
	"os"
	"strings"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/dde"
)

const deepinName = "deepin"

// DeepinFactory returns the color scheme backend for Deepin 23 and newer.
func DeepinFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return DeepinFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// DeepinFactoryWithEnv is DeepinFactory with a custom environment lookup and poll delay.
func DeepinFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return registry.Factory[domain.ColorScheme]{
		Name:     deepinName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return dde.Probe(r, getenv, dde.Appearance) },
		New: func() (domain.ColorScheme, error) {
			appearance, err := dde.Find(r, dde.Appearance)
			if err != nil {
				return nil, err
			}
			return &deepinBackend{appearance: appearance, portal: portal{r: r, sleep: sleep}}, nil
		},
	}
}

// deepinBackend switches the variant of the global theme: "name.dark", "name.light", or
// "name" alone, which follows sunrise and sunset and reads as no preference.
type deepinBackend struct {
	appearance dde.Endpoint
	portal     portal
}

func (b *deepinBackend) theme() (string, error) {
	var theme string
	if err := b.appearance.Get(&theme, "GlobalTheme"); err != nil {
		return "", err
	}
	if theme == "" {
		return "", fmt.Errorf("deepin reports no global theme")
	}
	return theme, nil
}

func deepinScheme(theme string) domain.ColorSchemePreference {
	switch {
	case strings.HasSuffix(theme, ".dark"):
		return domain.ColorSchemeDark
	case strings.HasSuffix(theme, ".light"):
		return domain.ColorSchemeLight
	}
	return domain.ColorSchemeDefault
}

func (b *deepinBackend) GetColorScheme() (domain.ColorSchemeState, error) {
	theme, err := b.theme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	st := domain.ColorSchemeState{Backend: deepinName, Scheme: deepinScheme(theme)}
	b.portal.check(&st, 1)
	return st, nil
}

func (b *deepinBackend) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	var suffix string
	switch pref {
	case domain.ColorSchemeDark, domain.ColorSchemeLight:
		suffix = "." + string(pref)
	case domain.ColorSchemeDefault:
	default:
		return domain.ColorSchemeState{}, fmt.Errorf("invalid argument: unknown color scheme %q", pref)
	}
	theme, err := b.theme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	want := strings.TrimSuffix(strings.TrimSuffix(theme, ".dark"), ".light") + suffix
	if want != theme {
		if err := b.appearance.Call("Set", "ss", "globaltheme", want); err != nil {
			return domain.ColorSchemeState{}, err
		}
		// The service applies the theme after it has replied.
		for i := 0; i < pollAttempts && theme != want; i++ {
			b.portal.sleep(pollInterval)
			if theme, err = b.theme(); err != nil {
				return domain.ColorSchemeState{}, err
			}
		}
		if theme != want {
			return domain.ColorSchemeState{}, fmt.Errorf("deepin did not switch to the %s theme (still %s); the theme may have no %s variant", want, theme, pref)
		}
	}
	st := domain.ColorSchemeState{Backend: deepinName, Scheme: pref}
	b.portal.check(&st, pollAttempts)
	return st, nil
}
