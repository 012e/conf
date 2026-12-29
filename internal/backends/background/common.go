package background

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
)

const (
	envDisplay           = "DISPLAY"
	envXDGStateHome      = "XDG_STATE_HOME"
	envXDGCurrentDesktop = "XDG_CURRENT_DESKTOP"
	stateFileName        = "background.json"
	confDirName          = "conf"
)

type bgEnv struct {
	getenv  func(string) string
	homeDir func() (string, error)
}

func normalizeEnv(getenv func(string) string, homeFn func() (string, error)) bgEnv {
	if getenv == nil {
		getenv = os.Getenv
	}
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	return bgEnv{getenv: getenv, homeDir: homeFn}
}

func (e bgEnv) stateFilePath() (string, error) {
	if xdg := strings.TrimSpace(e.getenv(envXDGStateHome)); xdg != "" {
		return filepath.Join(xdg, confDirName, stateFileName), nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", confDirName, stateFileName), nil
}

func (e bgEnv) fehbgPath() (string, error) {
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".fehbg"), nil
}

type persistedState struct {
	Backend string                   `json:"backend,omitempty"`
	Entries []domain.BackgroundEntry `json:"entries"`
}

func loadStateFile(path string) (persistedState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return persistedState{}, err
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		return persistedState{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return st, nil
}

func saveStateEntry(path, backend string, entry domain.BackgroundEntry) error {
	var st persistedState
	if existing, err := loadStateFile(path); err == nil {
		st = existing
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	st.Backend = backend
	if entry.Output == "" {
		st.Entries = []domain.BackgroundEntry{entry}
	} else {
		updated := false
		for i := range st.Entries {
			if st.Entries[i].Output == entry.Output {
				st.Entries[i] = entry
				updated = true
				break
			}
		}
		if !updated {
			st.Entries = append(st.Entries, entry)
		}
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode background state: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".conf-bg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmpName, path, err)
	}
	cleanup = false
	return nil
}

func isGNOMEDesktop(getenv func(string) string) bool {
	desktop := strings.ToLower(getenv(envXDGCurrentDesktop))
	if desktop == "" {
		return false
	}
	for tok := range strings.SplitSeq(desktop, ":") {
		switch strings.TrimSpace(tok) {
		case "gnome", "cinnamon", "unity", "budgie", "pantheon":
			return true
		}
	}
	return false
}

func applySolidColorX11(r execx.Runner, color string) error {
	if ok, _ := execx.HasCommand(r, "xsetroot"); !ok {
		return errors.New("xsetroot not found in PATH (required to set a solid background color on X11)")
	}
	_, err := r.Run("xsetroot", "-solid", color)
	return err
}
