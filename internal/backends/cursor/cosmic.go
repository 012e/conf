package cursor

import (
	"fmt"
	"os"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/tools/cosmicconfig"
)

const (
	cosmicName    = "cosmic"
	cosmicSizeKey = "cursor_size"
	// cosmicDefaultTheme is the theme cosmic-comp loads when XCURSOR_THEME is unset.
	cosmicDefaultTheme = "default"
)

var (
	_ domain.Cursor             = (*cosmicBackend)(nil)
	_ domain.CursorThemeCatalog = (*cosmicBackend)(nil)
)

// CosmicFactory returns the registry factory for the COSMIC compositor's cursor size.
func CosmicFactory() registry.Factory[domain.Cursor] {
	return CosmicFactoryWithEnv(os.Getenv, os.UserHomeDir)
}

// CosmicFactoryWithEnv is CosmicFactory with custom environment and home lookups.
func CosmicFactoryWithEnv(getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     cosmicName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, "COSMIC") {
				return registry.OtherDesktop("not a COSMIC session")
			}
			// COSMIC does not report its version. Per-mode wallpaper settings arrived in
			// 1.12, together with the compositor's cursor size.
			if !cosmicconfig.Open(env.getenv, "com.system76.CosmicBackground.Dark").Exists() {
				return registry.NotApplicable("the COSMIC cursor size setting needs COSMIC 1.12 or newer")
			}
			return registry.OK("COSMIC session")
		},
		New: func() (domain.Cursor, error) {
			return &cosmicBackend{env: env, comp: cosmicconfig.Open(env.getenv, "com.system76.CosmicComp")}, nil
		},
	}
}

type cosmicBackend struct {
	env  cursorEnv
	comp cosmicconfig.Component
}

func cosmicState(theme string, size int) domain.CursorState {
	return domain.CursorState{
		Backend:    cosmicName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    []domain.CursorTarget{{Target: cosmicName, Theme: theme, Size: size}},
	}
}

// GetCursor reports what cosmic-comp draws: the theme comes from its environment, and an
// unset size falls back to it too.
func (b *cosmicBackend) GetCursor() (domain.CursorState, error) {
	theme := b.env.getenv("XCURSOR_THEME")
	if theme == "" {
		theme = cosmicDefaultTheme
	}
	size, err := strconv.Atoi(b.env.getenv("XCURSOR_SIZE"))
	if err != nil || size <= 0 {
		size = domain.DefaultCursorSize
	}
	raw, ok, err := b.comp.Read(cosmicSizeKey)
	if err != nil {
		return domain.CursorState{}, err
	}
	if ok && raw != "None" {
		inner, some := cosmicconfig.Unwrap(raw, "Some")
		n, err := strconv.ParseUint(inner, 10, 32)
		if !some || err != nil {
			return domain.CursorState{}, fmt.Errorf("parse COSMIC %s: unexpected value %q", cosmicSizeKey, raw)
		}
		if n > 0 {
			size = int(n)
		}
	}
	return cosmicState(theme, size), nil
}

func (b *cosmicBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	cur, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	if opts.Theme != "" && opts.Theme != cur.Theme {
		return domain.CursorState{}, fmt.Errorf("COSMIC has no cursor theme setting: it uses XCURSOR_THEME from the session environment (currently %q); --backend xcursor changes the theme of X and GTK apps", cur.Theme)
	}
	if opts.Size == 0 {
		return cur, nil
	}
	if err := domain.ValidateCursorSize(opts.Size); err != nil {
		return domain.CursorState{}, err
	}
	if opts.DryRun {
		return cosmicState(cur.Theme, opts.Size), nil
	}
	if err := b.comp.Write(cosmicSizeKey, fmt.Sprintf("Some(%d)", opts.Size)); err != nil {
		return domain.CursorState{}, err
	}
	st, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	st.Warnings = []string{"already-running applications may need to be restarted to apply the new cursor size"}
	return st, nil
}

func (b *cosmicBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}
