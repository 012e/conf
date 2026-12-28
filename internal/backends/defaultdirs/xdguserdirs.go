package defaultdirs

import (
	"path/filepath"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

var _ domain.DefaultDirs = (*xdgUserDirsBackend)(nil)

// XdgUserDirsFactory returns the registry factory for the xdg-user-dir / xdg-user-dirs-update backend.
func XdgUserDirsFactory(r execx.Runner) registry.Factory[domain.DefaultDirs] {
	return xdgUserDirsFactoryWithEnv(r, defaultXDGEnv())
}

func xdgUserDirsFactoryWithEnv(r execx.Runner, env xdgEnv) registry.Factory[domain.DefaultDirs] {
	return registry.Factory[domain.DefaultDirs]{
		Name:     "xdg-user-dirs",
		Priority: 50,
		Probe: func() registry.ProbeResult {
			okDir, dirPath := execx.HasCommand(r, "xdg-user-dir")
			if !okDir {
				return registry.Fail("xdg-user-dir not found in PATH")
			}
			okUpdate, _ := execx.HasCommand(r, "xdg-user-dirs-update")
			if !okUpdate {
				return registry.Fail("xdg-user-dirs-update not found in PATH")
			}
			return registry.OK("xdg-user-dir at " + dirPath)
		},
		New: func() (domain.DefaultDirs, error) {
			return &xdgUserDirsBackend{
				r:   r,
				env: env,
			}, nil
		},
	}
}

type xdgUserDirsBackend struct {
	r   execx.Runner
	env xdgEnv
}

func (b *xdgUserDirsBackend) Get(key string) (domain.UserDir, error) {
	canonical, err := normalizeKey(key)
	if err != nil {
		return domain.UserDir{}, err
	}
	out, err := b.r.Run("xdg-user-dir", canonical)
	if err != nil {
		return domain.UserDir{}, err
	}
	cleanPath := filepath.Clean(strings.TrimRight(out, "\r\n"))
	home, homeErr := b.env.homeDir()
	raw := cleanPath
	disabled := false
	if homeErr == nil && home != "" {
		raw = formatUserDirRaw(cleanPath, home)
		disabled = cleanPath == home
	}
	return domain.UserDir{
		Key:      canonical,
		Path:     cleanPath,
		Raw:      raw,
		Exists:   isDir(cleanPath),
		Disabled: disabled,
		Source:   "xdg-user-dir",
	}, nil
}

func (b *xdgUserDirsBackend) List() ([]domain.UserDir, error) {
	keys := domain.StandardUserDirKeys()
	out := make([]domain.UserDir, 0, len(keys))
	for _, k := range keys {
		entry, err := b.Get(k)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

func (b *xdgUserDirsBackend) Set(key, path string) error {
	canonical, err := normalizeKey(key)
	if err != nil {
		return err
	}
	cleanPath, err := validateAbsPath(path)
	if err != nil {
		return err
	}
	_, err = b.r.Run("xdg-user-dirs-update", "--set", canonical, cleanPath)
	return err
}
