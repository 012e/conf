package defaultdirs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"conf/internal/domain"
	"conf/internal/registry"
)

var (
	_ domain.DefaultDirs        = (*userDirsBackend)(nil)
	_ domain.DefaultDirsManager = (*userDirsBackend)(nil)
)

// UserDirsFactory returns the registry factory for the pure-Go XDG user-dirs.dirs backend.
func UserDirsFactory() registry.Factory[domain.DefaultDirs] {
	return userDirsFactoryWithEnv(defaultXDGEnv())
}

func userDirsFactoryWithEnv(env xdgEnv) registry.Factory[domain.DefaultDirs] {
	return registry.Factory[domain.DefaultDirs]{
		Name:     "user-dirs",
		Priority: 100,
		Probe: func() registry.ProbeResult {
			cfgHome, err := env.configHome()
			if err != nil {
				return registry.Fail("cannot resolve XDG config directory: " + err.Error())
			}
			if err := checkConfigDirWritable(cfgHome); err != nil {
				return registry.Fail(err.Error())
			}
			target := filepath.Join(cfgHome, "user-dirs.dirs")
			if info, err := os.Stat(target); err == nil && info.IsDir() {
				return registry.Fail(fmt.Sprintf("%s is a directory, not a file", target))
			}
			return registry.OK(target)
		},
		New: func() (domain.DefaultDirs, error) {
			return &userDirsBackend{env: env}, nil
		},
	}
}

type userDirsBackend struct {
	env xdgEnv
}

func (b *userDirsBackend) loadFile() (*userDirsFile, string, string, error) {
	home, err := b.env.homeDir()
	if err != nil {
		return nil, "", "", err
	}
	targetPath, err := b.env.userDirsPath()
	if err != nil {
		return nil, "", "", err
	}
	f, err := readUserDirsFile(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return newUserDirsFile(), targetPath, home, nil
		}
		return nil, "", "", fmt.Errorf("read %s: %w", targetPath, err)
	}
	return f, targetPath, home, nil
}

func (b *userDirsBackend) resolveEntry(f *userDirsFile, canonical, targetPath, home string) (domain.UserDir, error) {
	var resolved, raw, source string
	if val, ok := f.entries[canonical]; ok {
		exp, err := expandUserDirValue(val, home)
		if err != nil {
			return domain.UserDir{}, err
		}
		resolved = exp
		raw = val
		source = targetPath
	} else {
		if canonical == domain.UserDirDesktop {
			resolved = filepath.Join(home, "Desktop")
			raw = "$HOME/Desktop"
		} else {
			resolved = home
			raw = homeToken
		}
		source = "default"
	}

	return domain.UserDir{
		Key:      canonical,
		Path:     resolved,
		Raw:      raw,
		Exists:   isDir(resolved),
		Disabled: resolved == home,
		Source:   source,
	}, nil
}

func (b *userDirsBackend) Get(key string) (domain.UserDir, error) {
	canonical, err := normalizeKey(key)
	if err != nil {
		return domain.UserDir{}, err
	}
	f, targetPath, home, err := b.loadFile()
	if err != nil {
		return domain.UserDir{}, err
	}
	return b.resolveEntry(f, canonical, targetPath, home)
}

func (b *userDirsBackend) List() ([]domain.UserDir, error) {
	f, targetPath, home, err := b.loadFile()
	if err != nil {
		return nil, err
	}
	keys := domain.StandardUserDirKeys()
	out := make([]domain.UserDir, 0, len(keys))
	for _, k := range keys {
		entry, err := b.resolveEntry(f, k, targetPath, home)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

func (b *userDirsBackend) Set(key, path string) error {
	canonical, err := normalizeKey(key)
	if err != nil {
		return err
	}
	cleanPath, err := validateAbsPath(path)
	if err != nil {
		return err
	}
	f, targetPath, home, err := b.loadFile()
	if err != nil {
		return err
	}
	f.set(canonical, formatUserDirQuoted(cleanPath, home))
	return writeFileAtomic(targetPath, f.encode())
}

func (b *userDirsBackend) Unset(key string) (bool, error) {
	canonical, err := normalizeKey(key)
	if err != nil {
		return false, err
	}
	targetPath, err := b.env.userDirsPath()
	if err != nil {
		return false, err
	}
	f, err := readUserDirsFile(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read %s: %w", targetPath, err)
	}
	if !f.unset(canonical) {
		return false, nil
	}
	if err := writeFileAtomic(targetPath, f.encode()); err != nil {
		return false, err
	}
	return true, nil
}

func (b *userDirsBackend) ConfiguredKeys() ([]string, error) {
	targetPath, err := b.env.userDirsPath()
	if err != nil {
		return nil, err
	}
	f, err := readUserDirsFile(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", targetPath, err)
	}
	var out []string
	for _, k := range domain.StandardUserDirKeys() {
		if _, ok := f.entries[k]; ok {
			out = append(out, k)
		}
	}
	return out, nil
}
