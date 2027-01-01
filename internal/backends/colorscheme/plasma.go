package colorscheme

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/kconfig"
)

const (
	plasmaName      = "plasma"
	plasmaApplyTool = "plasma-apply-colorscheme"
	kdeGlobals      = "kdeglobals"
	// Breeze Light's window background, which applies when no colors are configured.
	defaultWindowBackground = "239,240,241"
)

// PlasmaFactory returns the color scheme backend for KDE Plasma.
func PlasmaFactory(r execx.Runner) registry.Factory[domain.ColorScheme] {
	return PlasmaFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// PlasmaFactoryWithEnv is PlasmaFactory with a custom environment lookup and portal poll delay.
func PlasmaFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.ColorScheme] {
	return registry.Factory[domain.ColorScheme]{
		Name:     plasmaName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(getenv); !res.OK {
				return res
			}
			plasma := desktop.PlasmaVersion(getenv, r.LookPath)
			if res := kconfig.Probe(r, plasma); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, plasmaApplyTool); !ok {
				return registry.Missing(plasmaApplyTool)
			}
			return registry.OK(fmt.Sprintf("KDE Plasma %d session", plasma))
		},
		New: func() (domain.ColorScheme, error) {
			return &plasmaBackend{r: r, plasma: desktop.PlasmaVersion(getenv, r.LookPath), portal: portal{r: r, sleep: sleep}}, nil
		},
	}
}

type plasmaBackend struct {
	r      execx.Runner
	plasma int
	portal portal
}

func (b *plasmaBackend) GetColorScheme() (domain.ColorSchemeState, error) {
	scheme, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	st := domain.ColorSchemeState{Backend: plasmaName, Scheme: scheme}
	b.portal.check(&st, 1)
	return st, nil
}

func (b *plasmaBackend) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	var name string
	switch pref {
	case domain.ColorSchemeDark:
		name = "BreezeDark"
	case domain.ColorSchemeLight:
		name = "BreezeLight"
	case domain.ColorSchemeDefault:
		return domain.ColorSchemeState{}, errors.New("KDE Plasma has no \"no preference\" color scheme: use dark or light")
	default:
		return domain.ColorSchemeState{}, fmt.Errorf("invalid argument: unknown color scheme %q", pref)
	}

	got, err := b.scheme()
	if err != nil {
		return domain.ColorSchemeState{}, err
	}
	// Leave a custom scheme in place when it is already as dark or light as requested.
	if got != pref {
		if _, err := b.r.Run(plasmaApplyTool, name); err != nil {
			return domain.ColorSchemeState{}, err
		}
		if got, err = b.scheme(); err != nil {
			return domain.ColorSchemeState{}, err
		}
		if got != pref {
			return domain.ColorSchemeState{}, fmt.Errorf("colors are still %s after applying %s; try another color scheme in System Settings, then retry", got, name)
		}
	}

	st := domain.ColorSchemeState{Backend: plasmaName, Scheme: got}
	auto, err := kconfig.Open(b.r, kdeGlobals).ForPlasma(b.plasma).Group("KDE").Bool("AutomaticLookAndFeel", false)
	if err != nil {
		st.Warnings = append(st.Warnings, fmt.Sprintf("could not check for automatic day/night theme switching: %v", err))
	} else if auto {
		st.Warnings = append(st.Warnings, "automatic day/night theme switching is on and will replace this at its next switch; turn it off in System Settings to keep it")
	}
	b.portal.check(&st, pollAttempts)
	return st, nil
}

// scheme judges the window background the way Plasma's portal does, so custom schemes report correctly.
func (b *plasmaBackend) scheme() (domain.ColorSchemePreference, error) {
	raw, err := kconfig.Open(b.r, kdeGlobals).ForPlasma(b.plasma).Group("Colors:Window").String("BackgroundNormal", defaultWindowBackground)
	if err != nil {
		return "", err
	}
	gray, err := qGray(raw)
	if err != nil {
		return "", fmt.Errorf("parse %s window background: %w", kdeGlobals, err)
	}
	if gray < 192 {
		return domain.ColorSchemeDark, nil
	}
	return domain.ColorSchemeLight, nil
}

// qGray is Qt's gray level of a KConfig color: "r,g,b[,a]" or "#rrggbb".
func qGray(color string) (int, error) {
	invalid := fmt.Errorf("invalid color %q", color)
	var parts []string
	base := 10
	if hex, ok := strings.CutPrefix(color, "#"); ok {
		if len(hex) != 6 {
			return 0, invalid
		}
		parts, base = []string{hex[0:2], hex[2:4], hex[4:6]}, 16
	} else {
		parts = strings.Split(color, ",")
	}
	if len(parts) < 3 {
		return 0, invalid
	}
	var rgb [3]int
	for i := range rgb {
		n, err := strconv.ParseUint(strings.TrimSpace(parts[i]), base, 8)
		if err != nil {
			return 0, invalid
		}
		rgb[i] = int(n)
	}
	return (rgb[0]*11 + rgb[1]*16 + rgb[2]*5) / 32, nil
}
