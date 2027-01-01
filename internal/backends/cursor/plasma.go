package cursor

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/kconfig"
)

const (
	plasmaName         = "plasma"
	plasmaFile         = "kcminputrc"
	plasmaApplyTool    = "plasma-apply-cursortheme"
	plasmaDefaultTheme = "breeze_cursors"
)

var (
	_ domain.Cursor             = (*plasmaBackend)(nil)
	_ domain.CursorThemeCatalog = (*plasmaBackend)(nil)
)

// PlasmaFactory returns the registry factory for KDE Plasma cursor settings.
func PlasmaFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return PlasmaFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// PlasmaFactoryWithEnv is PlasmaFactory with custom environment and home lookups.
func PlasmaFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     plasmaName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(env.getenv); !res.OK {
				return res
			}
			plasma := desktop.PlasmaVersion(env.getenv, r.LookPath)
			if res := kconfig.Probe(r, plasma); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, plasmaApplyTool); !ok {
				return registry.Missing(plasmaApplyTool)
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			return registry.OK(fmt.Sprintf("KDE Plasma %d session", plasma))
		},
		New: func() (domain.Cursor, error) {
			return &plasmaBackend{r: r, env: env, plasma: desktop.PlasmaVersion(env.getenv, r.LookPath)}, nil
		},
	}
}

type plasmaBackend struct {
	r      execx.Runner
	env    cursorEnv
	plasma int
}

func (b *plasmaBackend) mouse() kconfig.Group {
	return kconfig.Open(b.r, plasmaFile).ForPlasma(b.plasma).WithNotify().Group("Mouse")
}

func plasmaState(theme string, size int) domain.CursorState {
	return domain.CursorState{
		Backend:    plasmaName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    []domain.CursorTarget{{Target: plasmaName, Theme: theme, Size: size, Path: plasmaFile}},
	}
}

func (b *plasmaBackend) GetCursor() (domain.CursorState, error) {
	theme, err := b.mouse().String("cursorTheme", plasmaDefaultTheme)
	if err != nil {
		return domain.CursorState{}, err
	}
	size, err := b.mouse().Int("cursorSize", domain.DefaultCursorSize)
	if err != nil {
		return domain.CursorState{}, err
	}
	return plasmaState(theme, size), nil
}

func (b *plasmaBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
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
	// The tool would read a leading dash as an option and keep only the last part of a path.
	if theme == "" || strings.HasPrefix(theme, "-") || strings.Contains(theme, "/") {
		return domain.CursorState{}, fmt.Errorf("invalid argument: invalid cursor theme name %q", theme)
	}
	if err := domain.ValidateCursorSize(size); err != nil {
		return domain.CursorState{}, err
	}
	if opts.DryRun {
		return plasmaState(theme, size), nil
	}
	if err := b.apply(cur, theme, size); err != nil {
		return domain.CursorState{}, err
	}

	st, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	if st.Theme != theme || st.Size != size {
		return domain.CursorState{}, errors.New("cursor change was not applied: Plasma kept its previous setting")
	}
	st.Warnings = []string{"already-running applications may need to be restarted to apply the new cursor"}
	return st, nil
}

// apply saves the size itself because plasma-apply-cursortheme never persists it: up to
// Plasma 6.7 --size only affects the running X server, and later releases ignore it. The
// tool also does nothing when the theme is already current.
func (b *plasmaBackend) apply(cur domain.CursorState, theme string, size int) error {
	// The size is written first so that the reload triggered by the tool sees both values.
	if size != cur.Size {
		if err := b.mouse().SetInt("cursorSize", size); err != nil {
			return err
		}
	}
	if theme != cur.Theme {
		args, err := b.applyArgs(theme, size)
		if err == nil {
			_, err = b.r.Run(plasmaApplyTool, args...)
		}
		if err != nil {
			if size != cur.Size {
				err = errors.Join(err, b.mouse().SetInt("cursorSize", cur.Size))
			}
			return fmt.Errorf("could not apply cursor theme %q (list installed themes with '%s --list-themes'): %w", theme, plasmaApplyTool, err)
		}
		return nil
	}
	// Send the signal System Settings sends on save, which makes KWin reload the cursor (5 = CursorChanged).
	if err := busctl.EmitUser(b.r, "/KGlobalSettings", "org.kde.KGlobalSettings", "notifyChange", "ii", "5", "0"); err != nil {
		return fmt.Errorf("settings saved but Plasma was not told to reload them: %w", err)
	}
	return nil
}

// applyArgs leaves out --size for early Plasma 5 releases, which reject it.
func (b *plasmaBackend) applyArgs(theme string, size int) ([]string, error) {
	if b.plasma == 5 {
		help, err := b.r.Run(plasmaApplyTool, "--help")
		if err != nil || !strings.Contains(help, "--size") {
			return []string{theme}, err
		}
	}
	return []string{"--size", strconv.Itoa(size), theme}, nil
}

func (b *plasmaBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}
