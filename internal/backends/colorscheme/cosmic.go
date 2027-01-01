package colorscheme

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/cosmicconfig"
)

const cosmicName = "cosmic"

// CosmicFactory returns the color scheme backend for COSMIC.
func CosmicFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return CosmicFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// CosmicFactoryWithEnv is CosmicFactory with a custom environment lookup and portal poll delay.
func CosmicFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return registry.Factory[domain.ColorScheme]{
		Name:     cosmicName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "COSMIC") {
				return registry.OtherDesktop("not a COSMIC session")
			}
			return registry.OK("COSMIC session")
		},
		New: func() (domain.ColorScheme, error) {
			return &cosmicBackend{
				mode:   cosmicconfig.Open(getenv, "com.system76.CosmicTheme.Mode"),
				portal: portal{r: r, sleep: sleep},
			}, nil
		},
	}
}

type cosmicBackend struct {
	mode   cosmicconfig.Component
	portal portal
}

func (b *cosmicBackend) flag(key string, fallback bool) (bool, error) {
	raw, ok, err := b.mode.Read(key)
	if err != nil || !ok {
		return fallback, err
	}
	v, err := cosmicconfig.Bool(raw)
	if err != nil {
		return false, fmt.Errorf("parse COSMIC %s: %w", key, err)
	}
	return v, nil
}

// scheme reads the mode; COSMIC is dark until told otherwise.
func (b *cosmicBackend) scheme() (domain.ColorSchemePreference, error) {
	dark, err := b.flag("is_dark", true)
	if err != nil {
		return "", err
	}
	if dark {
		return domain.ColorSchemeDark, nil
	}
	return domain.ColorSchemeLight, nil
}

func (b *cosmicBackend) GetColorScheme() (domain.ColorSchemeState, error) {
	scheme, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	st := domain.ColorSchemeState{Backend: cosmicName, Scheme: scheme}
	b.portal.check(&st, 1)
	return st, nil
}

func (b *cosmicBackend) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	switch pref {
	case domain.ColorSchemeDark, domain.ColorSchemeLight:
	case domain.ColorSchemeDefault:
		return domain.ColorSchemeState{}, errors.New("COSMIC has no \"no preference\" color scheme: use dark or light")
	default:
		return domain.ColorSchemeState{}, fmt.Errorf("invalid argument: unknown color scheme %q", pref)
	}
	if err := b.mode.Write("is_dark", strconv.FormatBool(pref == domain.ColorSchemeDark)); err != nil {
		return domain.ColorSchemeState{}, err
	}
	got, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	st := domain.ColorSchemeState{Backend: cosmicName, Scheme: got}
	if auto, err := b.flag("auto_switch", false); err != nil {
		st.Warnings = append(st.Warnings, fmt.Sprintf("could not check for automatic day/night theme switching: %v", err))
	} else if auto {
		st.Warnings = append(st.Warnings, "automatic day/night theme switching is on and will replace this at its next switch; turn it off in COSMIC Settings to keep it")
	}
	b.portal.check(&st, pollAttempts)
	return st, nil
}
