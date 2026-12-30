package background

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	gsettingsBackendName  = "gsettings"
	gnomeBackgroundSchema = "org.gnome.desktop.background"
)

var _ domain.Background = (*gsettingsBackend)(nil)

// GsettingsFactory returns the registry factory for GNOME/GTK desktop backgrounds via gsettings.
func GsettingsFactory(r execx.Runner) registry.Factory[domain.Background] {
	return GsettingsFactoryWithEnv(r, os.Getenv)
}

// GsettingsFactoryWithEnv returns the gsettings background factory using a custom env lookup.
func GsettingsFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Background]{
		Name:     gsettingsBackendName,
		Priority: 95,
		Probe: func() registry.ProbeResult {
			// Check binary first so empty-PATH probes always report "not found in PATH".
			if ok, _ := execx.HasCommand(r, gsettingsBackendName); !ok {
				return registry.Fail("gsettings not found in PATH")
			}
			if !isGNOMEDesktop(getenv) {
				return registry.Fail("not a GNOME/GTK desktop session")
			}
			out, err := r.Run(gsettingsBackendName, "list-schemas")
			if err != nil {
				return registry.Fail("gsettings unavailable: " + err.Error())
			}
			for line := range strings.SplitSeq(out, "\n") {
				if strings.TrimSpace(line) == gnomeBackgroundSchema {
					return registry.OK("GNOME background schema available")
				}
			}
			return registry.Fail(gnomeBackgroundSchema + " schema not found")
		},
		New: func() (domain.Background, error) {
			return &gsettingsBackend{r: r}, nil
		},
	}
}

type gsettingsBackend struct {
	r execx.Runner
}

func (b *gsettingsBackend) GetBackground() (domain.BackgroundState, error) {
	uriRaw, err := b.r.Run(gsettingsBackendName, "get", gnomeBackgroundSchema, "picture-uri")
	if err != nil {
		return domain.BackgroundState{}, err
	}
	optRaw, err := b.r.Run(gsettingsBackendName, "get", gnomeBackgroundSchema, "picture-options")
	if err != nil {
		return domain.BackgroundState{}, err
	}
	colorRaw, _ := b.r.Run(gsettingsBackendName, "get", gnomeBackgroundSchema, "primary-color")

	opt := unquoteGsettings(optRaw)
	color := unquoteGsettings(colorRaw)
	uri := unquoteGsettings(uriRaw)

	entry := domain.BackgroundEntry{
		Color: color,
		Mode:  gsettingsOptionToMode(opt),
	}
	if opt != "none" && uri != "" {
		entry.Path = decodeFileURI(uri)
	}
	return domain.BackgroundState{
		Backend: gsettingsBackendName,
		Entries: []domain.BackgroundEntry{entry},
		Source:  gnomeBackgroundSchema,
	}, nil
}

func (b *gsettingsBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	if strings.TrimSpace(opts.Output) != "" {
		return domain.BackgroundState{}, errors.New("gsettings backend does not support per-output backgrounds")
	}

	if opts.Path == "" && opts.Color != "" {
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "picture-options", "none"); err != nil {
			return domain.BackgroundState{}, err
		}
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "primary-color", opts.Color); err != nil {
			return domain.BackgroundState{}, err
		}
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "color-shading-type", "solid"); err != nil {
			return domain.BackgroundState{}, err
		}
		return domain.BackgroundState{
			Backend: gsettingsBackendName,
			Entries: []domain.BackgroundEntry{{Color: opts.Color}},
			Source:  gnomeBackgroundSchema,
		}, nil
	}

	if opts.Path == "" {
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}

	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	optVal, err := modeToGsettingsOption(mode)
	if err != nil {
		return domain.BackgroundState{}, err
	}

	fileURI := encodeFileURI(opts.Path)
	if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "picture-uri", fileURI); err != nil {
		return domain.BackgroundState{}, err
	}
	// Best-effort dark mode URI (present on GNOME 42+).
	_, _ = b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "picture-uri-dark", fileURI)
	if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "picture-options", optVal); err != nil {
		return domain.BackgroundState{}, err
	}
	if opts.Color != "" {
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeBackgroundSchema, "primary-color", opts.Color); err != nil {
			return domain.BackgroundState{}, err
		}
	}

	return domain.BackgroundState{
		Backend: gsettingsBackendName,
		Entries: []domain.BackgroundEntry{{
			Path:  opts.Path,
			Color: opts.Color,
			Mode:  mode,
		}},
		Source: gnomeBackgroundSchema,
	}, nil
}

func unquoteGsettings(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
	}
	return s
}

func encodeFileURI(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

func decodeFileURI(raw string) string {
	if !strings.HasPrefix(raw, "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return strings.TrimPrefix(raw, "file://")
	}
	return u.Path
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
