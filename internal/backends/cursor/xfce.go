package cursor

import (
	"errors"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/xfconf"
)

const (
	xfceBackendName = "xfce"
	xfceChannel     = "xsettings"
	xfceThemeProp   = "/Gtk/CursorThemeName"
	xfceSizeProp    = "/Gtk/CursorThemeSize"
)

var (
	_ domain.Cursor             = (*xfceBackend)(nil)
	_ domain.CursorThemeCatalog = (*xfceBackend)(nil)
)

// XfceFactory returns the registry factory for the Xfce cursor, applied by xfsettingsd.
func XfceFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return XfceFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// XfceFactoryWithEnv is XfceFactory with custom env and home lookup functions.
func XfceFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     xfceBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, "xfce") {
				return registry.OtherDesktop("not an Xfce session")
			}
			return xfconf.Probe(r)
		},
		New: func() (domain.Cursor, error) {
			return &xfceBackend{c: xfconf.New(r), env: env}, nil
		},
	}
}

type xfceBackend struct {
	c   xfconf.Client
	env cursorEnv
}

// GetCursor implements domain.Cursor.
func (b *xfceBackend) GetCursor() (domain.CursorState, error) {
	theme, err := b.c.String(xfceChannel, xfceThemeProp, "")
	if err != nil {
		return domain.CursorState{}, err
	}
	size, err := b.c.Int(xfceChannel, xfceSizeProp, 0)
	if err != nil {
		return domain.CursorState{}, err
	}
	if size <= 0 {
		size = domain.DefaultCursorSize
	}
	return xfceCursorState(theme, size), nil
}

// SetCursor implements domain.Cursor.
func (b *xfceBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	cur, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	theme, size := opts.Theme, opts.Size
	if theme == "" {
		theme = cur.Theme
	}
	if theme == "" {
		return domain.CursorState{}, errors.New("invalid argument: specify a cursor theme (no current theme configured)")
	}
	if size == 0 {
		size = cur.Size
	}
	if err := domain.ValidateCursorSize(size); err != nil {
		return domain.CursorState{}, err
	}
	if opts.DryRun {
		return xfceCursorState(theme, size), nil
	}
	if err := b.c.SetString(xfceChannel, xfceThemeProp, theme); err != nil {
		return domain.CursorState{}, err
	}
	if err := b.c.SetInt(xfceChannel, xfceSizeProp, size); err != nil {
		return domain.CursorState{}, err
	}
	st, err := b.GetCursor()
	if err != nil {
		return st, err
	}
	if st.Theme != theme || st.Size != size {
		return st, errors.New("xfconf kept the previous cursor")
	}
	st.Warnings = []string{"already-running applications may need to be restarted to apply the new cursor"}
	return st, nil
}

// ListCursorThemes implements domain.CursorThemeCatalog.
func (b *xfceBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	st, err := b.GetCursor()
	if err != nil {
		return nil, err
	}
	return listInstalledThemes(b.env, st.Theme)
}

func xfceCursorState(theme string, size int) domain.CursorState {
	return domain.CursorState{
		Backend:    xfceBackendName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    []domain.CursorTarget{{Target: xfceBackendName, Theme: theme, Size: size, Path: xfceChannel}},
	}
}
