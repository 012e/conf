package cursor

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"conf/internal/domain"
)

const (
	envDisplay           = "DISPLAY"
	envXDGConfigHome     = "XDG_CONFIG_HOME"
	envXDGDataHome       = "XDG_DATA_HOME"
	envXDGDataDirs       = "XDG_DATA_DIRS"
	envXDGCurrentDesktop = "XDG_CURRENT_DESKTOP"
	defaultXDGDataDirs   = "/usr/local/share:/usr/share"
)

type cursorEnv struct {
	getenv  func(string) string
	homeDir func() (string, error)
}

func normalizeEnv(getenv func(string) string, homeFn func() (string, error)) cursorEnv {
	if getenv == nil {
		getenv = os.Getenv
	}
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	return cursorEnv{getenv: getenv, homeDir: homeFn}
}

func (e cursorEnv) configHome() (string, error) {
	if xdg := strings.TrimSpace(e.getenv(envXDGConfigHome)); xdg != "" {
		return xdg, nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config"), nil
}

func (e cursorEnv) dataHome() (string, error) {
	if xdg := strings.TrimSpace(e.getenv(envXDGDataHome)); xdg != "" {
		return xdg, nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share"), nil
}

func (e cursorEnv) dataDirs() []string {
	raw := strings.TrimSpace(e.getenv(envXDGDataDirs))
	if raw == "" {
		raw = defaultXDGDataDirs
	}
	var out []string
	for _, dir := range strings.Split(raw, string(os.PathListSeparator)) {
		dir = strings.TrimSpace(dir)
		if dir != "" {
			out = append(out, dir)
		}
	}
	return out
}

func (e cursorEnv) iconSearchDirs() []string {
	var dirs []string
	if dh, err := e.dataHome(); err == nil {
		dirs = append(dirs, filepath.Join(dh, "icons"))
	}
	if home, err := e.homeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".icons"))
	}
	for _, dd := range e.dataDirs() {
		dirs = append(dirs, filepath.Join(dd, "icons"))
	}
	return dirs
}

func isGNOMEDesktop(getenv func(string) string) bool {
	desktop := strings.ToLower(getenv(envXDGCurrentDesktop))
	if desktop == "" {
		return false
	}
	for _, tok := range strings.Split(desktop, ":") {
		switch strings.TrimSpace(tok) {
		case "gnome", "cinnamon", "unity", "budgie", "pantheon":
			return true
		}
	}
	return false
}

func listInstalledThemes(env cursorEnv, activeTheme string) ([]domain.CursorTheme, error) {
	seen := map[string]bool{}
	var themes []domain.CursorTheme

	for _, base := range env.iconSearchDirs() {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == "default" || seen[name] {
				continue
			}
			themeDir := filepath.Join(base, name)
			cursorDir := filepath.Join(themeDir, "cursors")
			info, err := os.Stat(cursorDir)
			if err != nil || !info.IsDir() {
				continue
			}
			displayName, desc := readThemeMetadata(filepath.Join(themeDir, "index.theme"))
			seen[name] = true
			themes = append(themes, domain.CursorTheme{
				Name:        name,
				DisplayName: displayName,
				Description: desc,
				Path:        themeDir,
				Active:      activeTheme != "" && name == activeTheme,
			})
		}
	}

	sort.Slice(themes, func(i, j int) bool {
		return strings.ToLower(themes[i].Name) < strings.ToLower(themes[j].Name)
	})
	return themes, nil
}

func resolveCursorFile(env cursorEnv, theme string) string {
	if theme == "" {
		return ""
	}
	for _, base := range env.iconSearchDirs() {
		for _, name := range []string{"left_ptr", "default"} {
			candidate := filepath.Join(base, theme, "cursors", name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func readThemeMetadata(indexPath string) (displayName, description string) {
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return "", ""
	}
	inSection := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inSection = strings.EqualFold(trimmed, "[Icon Theme]")
			continue
		}
		if !inSection {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Name":
			if displayName == "" {
				displayName = strings.TrimSpace(v)
			}
		case "Comment":
			if description == "" {
				description = strings.TrimSpace(v)
			}
		}
	}
	return displayName, description
}
