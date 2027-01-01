package cursor

import (
	"errors"
	"os"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const (
	gsettingsBackendName = gsettings.Tool
	gnomeInterfaceSchema = "org.gnome.desktop.interface"
)

// gsettingsSchema describes where one desktop keeps its cursor-theme and cursor-size keys.
type gsettingsSchema struct {
	name     string // backend name
	schema   string
	desktops []string
}

var (
	_ domain.Cursor             = (*gsettingsBackend)(nil)
	_ domain.CursorThemeCatalog = (*gsettingsBackend)(nil)
)

// GsettingsFactory returns the registry factory for GNOME/GTK cursor settings via gsettings.
func GsettingsFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return GsettingsFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// GsettingsFactoryWithEnv returns the gsettings cursor factory using custom env and home lookup functions.
func GsettingsFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	// Cinnamon and MATE read their own schemas, so the GNOME key has no effect there.
	return gsettingsFactory(r, getenv, homeFn, gsettingsSchema{
		gsettingsBackendName, gnomeInterfaceSchema, []string{"gnome", "unity", "budgie", "pantheon"},
	})
}

// CinnamonFactory returns the registry factory for the Cinnamon cursor.
func CinnamonFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return CinnamonFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// CinnamonFactoryWithEnv is CinnamonFactory with custom env and home lookup functions.
func CinnamonFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	return gsettingsFactory(r, getenv, homeFn, gsettingsSchema{
		"cinnamon", "org.cinnamon.desktop.interface", []string{"x-cinnamon", "cinnamon"},
	})
}

// MateFactory returns the registry factory for the MATE cursor.
func MateFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return MateFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// MateFactoryWithEnv is MateFactory with custom env and home lookup functions.
func MateFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	return gsettingsFactory(r, getenv, homeFn, gsettingsSchema{
		"mate", "org.mate.peripherals-mouse", []string{"mate"},
	})
}

func gsettingsFactory(r execx.Runner, getenv func(string) string, homeFn func() (string, error), s gsettingsSchema) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     s.name,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, s.desktops...) {
				return registry.OtherDesktop("not a " + strings.Join(s.desktops, "/") + " desktop session")
			}
			return gsettings.New(r).Probe(s.schema)
		},
		New: func() (domain.Cursor, error) {
			return &gsettingsBackend{r: r, env: env, s: s}, nil
		},
	}
}

type gsettingsBackend struct {
	r   execx.Runner
	env cursorEnv
	s   gsettingsSchema
}

func (b *gsettingsBackend) GetCursor() (domain.CursorState, error) {
	c := gsettings.New(b.r)
	theme, err := c.String(b.s.schema, "cursor-theme")
	if err != nil {
		return domain.CursorState{}, err
	}
	size, err := c.Int(b.s.schema, "cursor-size")
	if err != nil {
		return domain.CursorState{}, err
	}
	if size <= 0 {
		size = domain.DefaultCursorSize
	}
	return b.state(theme, size), nil
}

func (b *gsettingsBackend) state(theme string, size int) domain.CursorState {
	return domain.CursorState{
		Backend:    b.s.name,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets: []domain.CursorTarget{
			{Target: b.s.name, Theme: theme, Size: size, Path: b.s.schema},
		},
	}
}

func (b *gsettingsBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	cur, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}

	theme := opts.Theme
	if theme == "" {
		theme = cur.Theme
	}
	if theme == "" {
		return domain.CursorState{}, errors.New("invalid argument: specify a cursor theme (no current theme configured)")
	}
	size := opts.Size
	if size == 0 {
		size = cur.Size
	}
	if size == 0 {
		size = domain.DefaultCursorSize
	}
	if err := domain.ValidateCursorSize(size); err != nil {
		return domain.CursorState{}, err
	}

	if !opts.DryRun {
		c := gsettings.New(b.r)
		if err := c.Set(b.s.schema, "cursor-theme", theme); err != nil {
			return domain.CursorState{}, err
		}
		if err := c.SetInt(b.s.schema, "cursor-size", size); err != nil {
			return domain.CursorState{}, err
		}
	}
	return b.state(theme, size), nil
}

func (b *gsettingsBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}
