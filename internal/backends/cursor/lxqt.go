package cursor

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/inifile"
)

const lxqtBackendName = "lxqt"

// LxqtFactory returns the registry factory for the LXQt cursor.
func LxqtFactory(r execx.Runner) registry.Factory[domain.Cursor] {
	return LxqtFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// LxqtFactoryWithEnv is LxqtFactory with custom env and home lookup functions.
func LxqtFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Cursor] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Cursor]{
		Name:     lxqtBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, "lxqt") {
				return registry.OtherDesktop("not an LXQt session")
			}
			return registry.OK("LXQt session settings")
		},
		New: func() (domain.Cursor, error) {
			return &sessionFileBackend{
				xcursor: &xcursorBackend{r: r, env: env},
				file: sessionFile{
					name: lxqtBackendName, path: "lxqt/session.conf", section: "Mouse",
					themeKey: "cursor_theme", sizeKey: "cursor_size",
					encode: inifile.QtString, decode: inifile.QtDecode,
				},
			}, nil
		},
	}
}

// sessionFile is the desktop-owned settings file a session manager applies at login,
// overriding the generic X11 cursor files.
type sessionFile struct {
	name, path, section, themeKey, sizeKey string
	encode, decode                         func(string) string
	// replaces means the user file hides the system one instead of merging with it.
	replaces bool
	// reload applies the file to the running session and returns a warning when it cannot.
	reload func() string
}

// sessionFileBackend writes the generic X11 files and then the session manager's file.
type sessionFileBackend struct {
	xcursor *xcursorBackend
	file    sessionFile
}

// GetCursor implements domain.Cursor.
func (b *sessionFileBackend) GetCursor() (domain.CursorState, error) {
	stack, dirs, err := b.load()
	if err != nil {
		return domain.CursorState{}, err
	}
	theme, _ := stack.Lookup(b.file.section, b.file.themeKey)
	theme = b.file.decode(theme)
	raw, _ := stack.Lookup(b.file.section, b.file.sizeKey)
	size, err := strconv.Atoi(b.file.decode(raw))
	if err != nil || size <= 0 {
		size = domain.DefaultCursorSize
	}
	return b.state(theme, size, filepath.Join(dirs[0], b.file.path)), nil
}

// SetCursor implements domain.Cursor.
func (b *sessionFileBackend) SetCursor(opts domain.CursorSetOptions) (domain.CursorState, error) {
	cur, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	if opts.Theme == "" {
		opts.Theme = cur.Theme
	}
	if opts.Theme == "" {
		return domain.CursorState{}, errors.New("invalid argument: specify a cursor theme (no current theme configured)")
	}
	if opts.Size == 0 {
		opts.Size = cur.Size
	}
	generic, err := b.xcursor.SetCursor(opts)
	if err != nil {
		return domain.CursorState{}, err
	}
	path := cur.Targets[0].Path
	st := b.state(opts.Theme, opts.Size, path)
	st.Warnings = generic.Warnings
	st.Targets = append(st.Targets, generic.Targets...)
	if opts.DryRun {
		return st, nil
	}
	if err := b.write(path, opts.Theme, opts.Size); err != nil {
		return domain.CursorState{}, err
	}
	got, err := b.GetCursor()
	if err != nil {
		return domain.CursorState{}, err
	}
	if got.Theme != opts.Theme || got.Size != opts.Size {
		return domain.CursorState{}, errors.New(path + " still holds the previous cursor")
	}
	if b.file.reload != nil {
		if warning := b.file.reload(); warning != "" {
			st.Warnings = append(st.Warnings, warning)
		}
	}
	return st, nil
}

// ListCursorThemes implements domain.CursorThemeCatalog.
func (b *sessionFileBackend) ListCursorThemes() ([]domain.CursorTheme, error) {
	st, err := b.GetCursor()
	if err != nil {
		return nil, err
	}
	return listInstalledThemes(b.xcursor.env, st.Theme)
}

func (b *sessionFileBackend) load() (inifile.Stack, []string, error) {
	dirs, err := inifile.ConfigDirs(b.xcursor.env.getenv, b.xcursor.env.homeDir)
	if err != nil {
		return nil, nil, err
	}
	search := dirs
	if b.file.replaces {
		for i, dir := range dirs {
			if _, err := os.Stat(filepath.Join(dir, b.file.path)); err == nil {
				search = dirs[i : i+1]
				break
			}
		}
	}
	stack, err := inifile.LoadStack(search, b.file.path)
	return stack, dirs, err
}

func (b *sessionFileBackend) write(path, theme string, size int) error {
	stack, _, err := b.load()
	if err != nil {
		return err
	}
	f, err := inifile.Load(path)
	if err != nil {
		return err
	}
	// A new user file that hides the system one has to start as its copy.
	if b.file.replaces {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && len(stack) > 0 {
			f = stack[0]
		}
	}
	f.Set(b.file.section, b.file.themeKey, b.file.encode(theme))
	f.Set(b.file.section, b.file.sizeKey, strconv.Itoa(size))
	return f.Save(path)
}

func (b *sessionFileBackend) state(theme string, size int, path string) domain.CursorState {
	return domain.CursorState{
		Backend:    b.file.name,
		Theme:      theme,
		Size:       size,
		Consistent: true,
		Targets:    []domain.CursorTarget{{Target: b.file.name, Theme: theme, Size: size, Path: path}},
	}
}
