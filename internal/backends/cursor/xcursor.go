package cursor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const xcursorBackendName = "xcursor"

var (
	_ domain.Cursor             = (*xcursorBackend)(nil)
	_ domain.CursorThemeCatalog = (*xcursorBackend)(nil)
)

// XcursorFactory returns the registry factory for the pure-Go X11/XDG cursor config backend.
func XcursorFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return XcursorFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// XcursorFactoryWithEnv returns the xcursor factory using custom env and home lookup functions.
func XcursorFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     xcursorBackendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			// Plasma keeps its own cursor setting and ignores these files.
			if desktop.ProbePlasma(env.getenv).OK {
				return registry.NotApplicable("KDE Plasma ignores cursor config files (use the plasma backend)")
			}
			home, err := env.homeDir()
			if err != nil {
				return registry.Fail("cannot resolve home directory: " + err.Error())
			}
			if err := checkDirWritable(home); err != nil {
				return registry.Fail(err.Error())
			}
			cfgHome, err := env.configHome()
			if err != nil {
				return registry.Fail("cannot resolve XDG config directory: " + err.Error())
			}
			if err := checkDirWritable(cfgHome); err != nil {
				return registry.Fail(err.Error())
			}
			return registry.OK("X11/XDG cursor config files")
		},
		New: func() (domain.Cursor, error) {
			return &xcursorBackend{r: r, env: env}, nil
		},
	}
}

type xcursorBackend struct {
	r   execx.Runner
	env cursorEnv
}

type xcursorPaths struct {
	xresources       string
	iconsDefault     string
	gtk3             string
	gtk4             string
	gtk2             string
	xsettingsd       string
	xsettingsdLegacy string
}

func (b *xcursorBackend) paths() (xcursorPaths, error) {
	home, err := b.env.homeDir()
	if err != nil {
		return xcursorPaths{}, err
	}
	cfgHome, err := b.env.configHome()
	if err != nil {
		return xcursorPaths{}, err
	}
	return xcursorPaths{
		xresources:       filepath.Join(home, ".Xresources"),
		iconsDefault:     filepath.Join(home, ".icons", "default", "index.theme"),
		gtk3:             filepath.Join(cfgHome, "gtk-3.0", "settings.ini"),
		gtk4:             filepath.Join(cfgHome, "gtk-4.0", "settings.ini"),
		gtk2:             filepath.Join(home, ".gtkrc-2.0"),
		xsettingsd:       filepath.Join(cfgHome, "xsettingsd", "xsettingsd.conf"),
		xsettingsdLegacy: filepath.Join(home, ".xsettingsd"),
	}, nil
}

func (b *xcursorBackend) GetCursor() (domain.CursorState, error) {
	paths, err := b.paths()
	if err != nil {
		return domain.CursorState{}, err
	}

	xrTheme, xrSize, err := readXresources(paths.xresources)
	if err != nil {
		return domain.CursorState{}, fmt.Errorf("read %s: %w", paths.xresources, err)
	}
	idTheme, err := readIconsDefault(paths.iconsDefault)
	if err != nil {
		return domain.CursorState{}, fmt.Errorf("read %s: %w", paths.iconsDefault, err)
	}
	g3Theme, g3Size, err := readGTKSettings(paths.gtk3)
	if err != nil {
		return domain.CursorState{}, fmt.Errorf("read %s: %w", paths.gtk3, err)
	}
	g4Theme, g4Size, err := readGTKSettings(paths.gtk4)
	if err != nil {
		return domain.CursorState{}, fmt.Errorf("read %s: %w", paths.gtk4, err)
	}

	targets := []domain.CursorTarget{
		{Target: "xresources", Theme: xrTheme, Size: xrSize, Path: paths.xresources},
		{Target: "icons-default", Theme: idTheme, Path: paths.iconsDefault},
		{Target: "gtk3", Theme: g3Theme, Size: g3Size, Path: paths.gtk3},
		{Target: "gtk4", Theme: g4Theme, Size: g4Size, Path: paths.gtk4},
	}

	theme := firstNonEmpty(xrTheme, idTheme, g3Theme, g4Theme)
	size := firstPositive(xrSize, g3Size, g4Size)
	if size == 0 {
		size = domain.DefaultCursorSize
	}

	consistent := isConsistent(targets)
	var warnings []string
	if !consistent {
		warnings = append(warnings, "cursor settings differ across config files (run 'conf personalization cursor set' to synchronize)")
	}

	return domain.CursorState{
		Backend:    xcursorBackendName,
		Theme:      theme,
		Size:       size,
		Consistent: consistent,
		Targets:    targets,
		Warnings:   warnings,
	}, nil
}

func (b *xcursorBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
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

	paths, err := b.paths()
	if err != nil {
		return domain.CursorState{}, err
	}

	var warnings []string
	if !opts.DryRun {
		if err := writeXresources(paths.xresources, theme, size); err != nil {
			return domain.CursorState{}, err
		}
		if err := writeIconsDefault(paths.iconsDefault, theme); err != nil {
			return domain.CursorState{}, err
		}
		if err := writeGTKSettings(paths.gtk3, theme, size); err != nil {
			return domain.CursorState{}, err
		}
		if err := writeGTKSettings(paths.gtk4, theme, size); err != nil {
			return domain.CursorState{}, err
		}

		if exists, err := fileExists(paths.gtk2); err != nil {
			warnings = append(warnings, fmt.Sprintf("stat %s failed: %v", paths.gtk2, err))
		} else if exists {
			if err := writeGTK2Settings(paths.gtk2, theme, size); err != nil {
				warnings = append(warnings, fmt.Sprintf("update %s failed: %v", paths.gtk2, err))
			}
		}

		updatedXsettingsd := false
		for _, p := range []string{paths.xsettingsd, paths.xsettingsdLegacy} {
			if exists, err := fileExists(p); err != nil {
				warnings = append(warnings, fmt.Sprintf("stat %s failed: %v", p, err))
			} else if exists {
				if err := writeXsettingsd(p, theme, size); err != nil {
					warnings = append(warnings, fmt.Sprintf("update %s failed: %v", p, err))
				} else {
					updatedXsettingsd = true
				}
			}
		}

		if b.r != nil && b.env.getenv(envDisplay) != "" {
			if ok, _ := execx.HasCommand(b.r, "xrdb"); ok {
				if _, err := b.r.Run("xrdb", "-merge", paths.xresources); err != nil {
					warnings = append(warnings, fmt.Sprintf("xrdb -merge failed: %v", err))
				}
			}
			if ok, _ := execx.HasCommand(b.r, "xsetroot"); ok {
				if cursorFile := resolveCursorFile(b.env, theme); cursorFile != "" {
					if _, err := b.r.Run("xsetroot", "-xcf", cursorFile, strconv.Itoa(size)); err != nil {
						if _, fbErr := b.r.Run("xsetroot", "-cursor_name", "left_ptr"); fbErr != nil {
							warnings = append(warnings, fmt.Sprintf("xsetroot cursor refresh failed: %v", fbErr))
						}
					}
				} else if _, err := b.r.Run("xsetroot", "-cursor_name", "left_ptr"); err != nil {
					warnings = append(warnings, fmt.Sprintf("xsetroot cursor refresh failed: %v", err))
				}
			}
			if updatedXsettingsd {
				if ok, _ := execx.HasCommand(b.r, "pkill"); ok {
					_, _ = b.r.Run("pkill", "-HUP", "-x", "xsettingsd")
				}
			}
		}

		if b.r != nil {
			// Best effort: GTK apps may follow the GNOME keys even outside GNOME.
			if c := gsettings.New(b.r); c.Probe(gnomeInterfaceSchema).OK {
				_ = c.Set(gnomeInterfaceSchema, "cursor-theme", theme)
				_ = c.SetInt(gnomeInterfaceSchema, "cursor-size", size)
			}
		}
		warnings = append(warnings, b.applyToCompositor(theme, size)...)
		warnings = append(warnings, "already-running applications may need to be restarted to apply the new cursor")
	}

	targets := []domain.CursorTarget{
		{Target: "xresources", Theme: theme, Size: size, Path: paths.xresources},
		{Target: "icons-default", Theme: theme, Path: paths.iconsDefault},
		{Target: "gtk3", Theme: theme, Size: size, Path: paths.gtk3},
		{Target: "gtk4", Theme: theme, Size: size, Path: paths.gtk4},
	}

	return domain.CursorState{
		Backend:    xcursorBackendName,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    targets,
		Warnings:   warnings,
	}, nil
}

func (b *xcursorBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	active := ""
	if st, err := b.GetCursor(); err == nil {
		active = st.Theme
	}
	return listInstalledThemes(b.env, active)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func isConsistent(targets []domain.CursorTarget) bool {
	var (
		refTheme string
		refSize  int
	)
	for _, t := range targets {
		if t.Theme != "" {
			if refTheme == "" {
				refTheme = t.Theme
			} else if t.Theme != refTheme {
				return false
			}
		}
		if t.Size > 0 {
			if refSize == 0 {
				refSize = t.Size
			} else if t.Size != refSize {
				return false
			}
		}
	}
	return true
}
