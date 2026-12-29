package cursor

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	gsettingsBackendName = "gsettings"
	gnomeInterfaceSchema = "org.gnome.desktop.interface"
)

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
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     gsettingsBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			// Check binary first so empty-PATH probes always report "not found in PATH".
			if ok, _ := execx.HasCommand(r, gsettingsBackendName); !ok {
				return registry.Fail("gsettings not found in PATH")
			}
			if !isGNOMEDesktop(env.getenv) {
				return registry.Fail("not a GNOME/GTK desktop session")
			}
			found, err := hasGsettingsSchema(r, gnomeInterfaceSchema)
			if err != nil {
				return registry.Fail("gsettings unavailable: " + err.Error())
			}
			if found {
				return registry.OK("GNOME interface schema available")
			}
			return registry.Fail(gnomeInterfaceSchema + " schema not found")
		},
		New: func() (domain.Cursor, error) {
			return &gsettingsBackend{r: r, env: env}, nil
		},
	}
}

type gsettingsBackend struct {
	r   execx.Runner
	env cursorEnv
}

func (b *gsettingsBackend) GetCursor() (domain.CursorState, error) {
	themeRaw, err := b.r.Run(gsettingsBackendName, "get", gnomeInterfaceSchema, "cursor-theme")
	if err != nil {
		return domain.CursorState{}, err
	}
	sizeRaw, err := b.r.Run(gsettingsBackendName, "get", gnomeInterfaceSchema, "cursor-size")
	if err != nil {
		return domain.CursorState{}, err
	}
	theme := unquoteGsettings(themeRaw)
	size, _ := strconv.Atoi(strings.TrimSpace(sizeRaw))
	if size <= 0 {
		size = domain.DefaultCursorSize
	}
	return domain.CursorState{
		Backend:    gsettingsBackendName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets: []domain.CursorTarget{
			{Target: gsettingsBackendName, Theme: theme, Size: size, Path: gnomeInterfaceSchema},
		},
	}, nil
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
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeInterfaceSchema, "cursor-theme", theme); err != nil {
			return domain.CursorState{}, err
		}
		if _, err := b.r.Run(gsettingsBackendName, "set", gnomeInterfaceSchema, "cursor-size", strconv.Itoa(size)); err != nil {
			return domain.CursorState{}, err
		}
	}

	return domain.CursorState{
		Backend:    gsettingsBackendName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets: []domain.CursorTarget{
			{Target: gsettingsBackendName, Theme: theme, Size: size, Path: gnomeInterfaceSchema},
		},
	}, nil
}

func (b *gsettingsBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}

func hasGsettingsSchema(r execx.Runner, schema string) (bool, error) {
	out, err := r.Run(gsettingsBackendName, "list-schemas")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == schema {
			return true, nil
		}
	}
	return false, nil
}

func unquoteGsettings(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
	}
	return s
}
