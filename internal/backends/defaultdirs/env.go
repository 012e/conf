package defaultdirs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"conf/internal/domain"
)

// xdgEnv encapsulates environment lookups for XDG Base Directory resolution.
// Tests can inject custom getenv/userHomeDir functions to stay fully isolated.
type xdgEnv struct {
	getenv      func(string) string
	userHomeDir func() (string, error)
}

func defaultXDGEnv() xdgEnv {
	return xdgEnv{
		getenv:      os.Getenv,
		userHomeDir: os.UserHomeDir,
	}
}

func (e xdgEnv) get(key string) string {
	if e.getenv != nil {
		return e.getenv(key)
	}
	return os.Getenv(key)
}

func (e xdgEnv) homeDir() (string, error) {
	var home string
	var err error
	if e.userHomeDir != nil {
		home, err = e.userHomeDir()
	} else {
		home, err = os.UserHomeDir()
	}
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return "", errors.New("user home directory is empty")
	}
	return filepath.Clean(home), nil
}

func (e xdgEnv) configHome() (string, error) {
	if v := strings.TrimSpace(e.get("XDG_CONFIG_HOME")); v != "" && filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

func (e xdgEnv) userDirsPath() (string, error) {
	cfgHome, err := e.configHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgHome, "user-dirs.dirs"), nil
}

func checkConfigDirWritable(dir string) error {
	cur := filepath.Clean(dir)
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("XDG config path %s is not a directory", cur)
			}
			if info.Mode().Perm()&0o200 == 0 {
				return fmt.Errorf("XDG config directory %s is not writable", cur)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat XDG config directory %s: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("cannot locate existing ancestor for %s", dir)
		}
		cur = parent
	}
}

func normalizeKey(key string) (string, error) {
	k := strings.ToUpper(strings.TrimSpace(key))
	for _, std := range domain.StandardUserDirKeys() {
		if k == std {
			return std, nil
		}
	}
	return "", fmt.Errorf("unknown user directory key %q", key)
}

func validateAbsPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("directory path must not be empty")
	}
	if strings.ContainsAny(path, "\r\n\x00") {
		return "", fmt.Errorf("invalid directory path %q", path)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("directory path %q must be absolute", path)
	}
	return filepath.Clean(path), nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
