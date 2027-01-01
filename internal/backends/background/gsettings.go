package background

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const (
	gsettingsBackendName  = gsettings.Tool
	gnomeBackgroundSchema = "org.gnome.desktop.background"
	gnomeOptionsKey       = "picture-options"
	gnomeColorKey         = "primary-color"
	gsettingsURIKey       = "picture-uri"
	gsettingsCinnamon     = "cinnamon"
	gsettingsMate         = "mate"
)

// gsettingsSchema describes where one desktop keeps its wallpaper.
type gsettingsSchema struct {
	name     string // backend name
	priority int
	schema   string
	desktops []string
	// plainPath stores a file path under picture-filename instead of a URI under picture-uri.
	// Such schemas also lack the "none" picture option.
	plainPath bool
}

var _ domain.Background = (*gsettingsBackend)(nil)

// GsettingsFactory returns the registry factory for GNOME/GTK desktop backgrounds via gsettings.
func GsettingsFactory(r execx.Runner) registry.Factory[domain.Background] {
	return GsettingsFactoryWithEnv(r, os.Getenv)
}

// GsettingsFactoryWithEnv returns the gsettings background factory using a custom env lookup.
func GsettingsFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return gsettingsFactory(r, getenv, gsettingsSchema{
		name: gsettingsBackendName, priority: 95, schema: gnomeBackgroundSchema,
		// Cinnamon and MATE read their own schemas.
		desktops: []string{"gnome", "unity", "budgie", "pantheon"},
	})
}

// CinnamonFactory returns the registry factory for the Cinnamon wallpaper.
func CinnamonFactory(r execx.Runner) registry.Factory[domain.Background] {
	return CinnamonFactoryWithEnv(r, os.Getenv)
}

// CinnamonFactoryWithEnv is CinnamonFactory with a custom environment lookup.
func CinnamonFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return gsettingsFactory(r, getenv, gsettingsSchema{
		name: gsettingsCinnamon, priority: 110, schema: "org.cinnamon.desktop.background",
		desktops: []string{"x-cinnamon", gsettingsCinnamon},
	})
}

// MateFactory returns the registry factory for the MATE wallpaper.
func MateFactory(r execx.Runner) registry.Factory[domain.Background] {
	return MateFactoryWithEnv(r, os.Getenv)
}

// MateFactoryWithEnv is MateFactory with a custom environment lookup.
func MateFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return gsettingsFactory(r, getenv, gsettingsSchema{
		name: gsettingsMate, priority: 110, schema: "org.mate.background",
		desktops: []string{gsettingsMate}, plainPath: true,
	})
}

func gsettingsFactory(r execx.Runner, getenv func(string) string, s gsettingsSchema) registry.Factory[domain.Background] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Background]{
		Name:     s.name,
		Priority: s.priority,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, s.desktops...) {
				return registry.OtherDesktop("not a " + strings.Join(s.desktops, "/") + " desktop session")
			}
			return gsettings.New(r).Probe(s.schema)
		},
		New: func() (domain.Background, error) {
			return &gsettingsBackend{gs: gsettings.New(r), s: s}, nil
		},
	}
}

type gsettingsBackend struct {
	gs gsettings.Client
	s  gsettingsSchema
}

func (b *gsettingsBackend) pathKey() string {
	if b.s.plainPath {
		return "picture-filename"
	}
	return gsettingsURIKey
}

func (b *gsettingsBackend) GetBackground() (domain.BackgroundState, error) {
	values := map[string]string{}
	for _, key := range []string{b.pathKey(), gnomeOptionsKey, gnomeColorKey} {
		v, err := b.gs.String(b.s.schema, key)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		values[key] = v
	}

	opt, uri := values[gnomeOptionsKey], values[b.pathKey()]
	entry := domain.BackgroundEntry{
		Color: values[gnomeColorKey],
		Mode:  gsettingsOptionToMode(opt),
	}
	if opt != "none" && uri != "" {
		entry.Path = decodeFileURI(uri)
		if b.s.plainPath {
			entry.Path = uri
		}
	}
	if b.s.plainPath && entry.Path == "" {
		entry.Mode = ""
	}
	return b.state(entry), nil
}

func (b *gsettingsBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	if strings.TrimSpace(opts.Output) != "" {
		return domain.BackgroundState{}, fmt.Errorf("%s backend does not support per-output backgrounds", b.s.name)
	}

	if opts.Path == "" {
		if opts.Color == "" {
			return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
		}
		hide := [2]string{gnomeOptionsKey, "none"}
		if b.s.plainPath {
			hide = [2]string{b.pathKey(), ""}
		}
		err := b.set(hide, [2]string{gnomeColorKey, opts.Color}, [2]string{"color-shading-type", "solid"})
		if err != nil {
			return domain.BackgroundState{}, err
		}
		return b.state(domain.BackgroundEntry{Color: opts.Color}), nil
	}

	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	optVal, err := modeToGsettingsOption(mode)
	if err != nil {
		return domain.BackgroundState{}, err
	}

	var settings [][2]string
	if b.s.plainPath {
		// MATE draws nothing while draw-background is off.
		settings = [][2]string{{"draw-background", "true"}, {b.pathKey(), opts.Path}}
	} else {
		fileURI := encodeFileURI(opts.Path)
		settings = [][2]string{{gsettingsURIKey, fileURI}}
		// The dark mode URI exists only on GNOME 42+.
		dark, err := b.gs.HasKey(b.s.schema, "picture-uri-dark")
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if dark {
			settings = append(settings, [2]string{"picture-uri-dark", fileURI})
		}
	}
	settings = append(settings, [2]string{gnomeOptionsKey, optVal})
	if opts.Color != "" {
		settings = append(settings, [2]string{gnomeColorKey, opts.Color})
	}
	if err := b.set(settings...); err != nil {
		return domain.BackgroundState{}, err
	}
	return b.state(domain.BackgroundEntry{Path: opts.Path, Color: opts.Color, Mode: mode}), nil
}

// set writes key/value pairs to the background schema in order.
func (b *gsettingsBackend) set(settings ...[2]string) error {
	for _, kv := range settings {
		if err := b.gs.Set(b.s.schema, kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

func (b *gsettingsBackend) state(entry domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{
		Backend: b.s.name,
		Entries: []domain.BackgroundEntry{entry},
		Source:  b.s.schema,
	}
}

func gsettingsOptionToMode(opt string) domain.BackgroundMode {
	switch strings.ToLower(strings.TrimSpace(opt)) {
	case "zoom":
		return domain.BackgroundModeFill
	case "scaled":
		return domain.BackgroundModeFit
	case "stretched":
		return domain.BackgroundModeStretch
	case "centered":
		return domain.BackgroundModeCenter
	case "wallpaper":
		return domain.BackgroundModeTile
	case "spanned":
		return domain.BackgroundModeSpan
	default:
		return ""
	}
}

func modeToGsettingsOption(mode domain.BackgroundMode) (string, error) {
	switch mode {
	case domain.BackgroundModeFill:
		return "zoom", nil
	case domain.BackgroundModeFit:
		return "scaled", nil
	case domain.BackgroundModeStretch:
		return "stretched", nil
	case domain.BackgroundModeCenter:
		return "centered", nil
	case domain.BackgroundModeTile:
		return "wallpaper", nil
	case domain.BackgroundModeSpan:
		return "spanned", nil
	default:
		return "", fmt.Errorf("invalid argument: unknown background mode %q", mode)
	}
}
