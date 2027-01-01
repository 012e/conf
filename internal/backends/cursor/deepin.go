package cursor

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/dde"
)

const (
	deepinName         = "deepin"
	deepinPollAttempts = 10
	deepinPollInterval = 100 * time.Millisecond
)

var (
	_ domain.Cursor             = (*deepinBackend)(nil)
	_ domain.CursorThemeCatalog = (*deepinBackend)(nil)
)

// DeepinFactory returns the registry factory for Deepin cursor settings.
func DeepinFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return DeepinFactoryWithEnv(r, os.Getenv, os.UserHomeDir, time.Sleep)
}

// DeepinFactoryWithEnv is DeepinFactory with custom environment and home lookups and poll delay.
func DeepinFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error), sleep func(time.Duration)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     deepinName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return dde.Probe(r, env.getenv, dde.Appearance) },
		New: func() (domain.Cursor, error) {
			appearance, err := dde.Find(r, dde.Appearance)
			if err != nil {
				return nil, err
			}
			return &deepinBackend{appearance: appearance, env: env, sleep: sleep}, nil
		},
	}
}

type deepinBackend struct {
	appearance dde.Endpoint
	env        cursorEnv
	sleep      func(time.Duration)
}

func deepinState(theme string, size int) domain.CursorState {
	return domain.CursorState{
		Backend:    deepinName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    []domain.CursorTarget{{Target: deepinName, Theme: theme, Size: size}},
	}
}

func (b *deepinBackend) GetCursor() (domain.CursorState, error) {
	var theme string
	if err := b.appearance.Get(&theme, "CursorTheme"); err != nil {
		return domain.CursorState{}, err
	}
	var size int
	if err := b.appearance.Get(&size, "CursorSize"); err != nil {
		return domain.CursorState{}, err
	}
	return deepinState(theme, size), nil
}

// wait polls until ok accepts the state: the service applies changes after it has replied.
func (b *deepinBackend) wait(ok func(domain.CursorState) bool) (domain.CursorState, error) {
	for i := 0; ; i++ {
		st, err := b.GetCursor()
		if err != nil || ok(st) {
			return st, err
		}
		if i == deepinPollAttempts {
			return st, fmt.Errorf("cursor change was not applied: Deepin still has theme %q, size %d", st.Theme, st.Size)
		}
		b.sleep(deepinPollInterval)
	}
}

func (b *deepinBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	cur, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	theme, size := opts.Theme, opts.Size
	if theme == "" {
		theme = cur.Theme
	}
	if size == 0 {
		size = cur.Size
	}
	if theme == "" {
		return domain.CursorState{}, errors.New("invalid argument: no cursor theme is set; pass --theme")
	}
	if err := domain.ValidateCursorSize(size); err != nil {
		return domain.CursorState{}, err
	}
	if opts.DryRun {
		return deepinState(theme, size), nil
	}
	if theme != cur.Theme {
		if err := b.appearance.Call("Set", "ss", "cursor", theme); err != nil {
			return domain.CursorState{}, err
		}
		if _, err := b.wait(func(st domain.CursorState) bool { return st.Theme == theme }); err != nil {
			return domain.CursorState{}, err
		}
	}
	// Deepin picks a size the new theme has, so an explicit size is written afterwards.
	if opts.Size != 0 {
		if err := b.appearance.Set("CursorSize", "i", strconv.Itoa(size)); err != nil {
			return domain.CursorState{}, err
		}
	}
	st, err := b.wait(func(st domain.CursorState) bool {
		return st.Theme == theme && (opts.Size == 0 || st.Size == size)
	})
	if err != nil {
		return domain.CursorState{}, err
	}
	st.Warnings = []string{"restart running applications that still show the old cursor"}
	return st, nil
}

func (b *deepinBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}
