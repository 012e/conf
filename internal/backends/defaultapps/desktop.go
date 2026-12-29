package defaultapps

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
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
	if e.userHomeDir != nil {
		return e.userHomeDir()
	}
	return os.UserHomeDir()
}

func (e xdgEnv) configHome() (string, error) {
	if v := strings.TrimSpace(e.get("XDG_CONFIG_HOME")); v != "" && filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	if strings.TrimSpace(home) == "" {
		return "", errors.New("user home directory is empty")
	}
	return filepath.Join(home, ".config"), nil
}

func (e xdgEnv) configDirs() []string {
	dirs := splitAbsPaths(e.get("XDG_CONFIG_DIRS"))
	if len(dirs) == 0 {
		return []string{"/etc/xdg"}
	}
	return dirs
}

func (e xdgEnv) dataHome() (string, error) {
	if v := strings.TrimSpace(e.get("XDG_DATA_HOME")); v != "" && filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	home, err := e.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	if strings.TrimSpace(home) == "" {
		return "", errors.New("user home directory is empty")
	}
	return filepath.Join(home, ".local", "share"), nil
}

func (e xdgEnv) dataDirs() []string {
	dirs := splitAbsPaths(e.get("XDG_DATA_DIRS"))
	if len(dirs) == 0 {
		return []string{"/usr/local/share", "/usr/share"}
	}
	return dirs
}

func (e xdgEnv) allDataDirs() []string {
	var out []string
	seen := make(map[string]bool)
	if dh, err := e.dataHome(); err == nil && dh != "" {
		seen[dh] = true
		out = append(out, dh)
	}
	for _, d := range e.dataDirs() {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func (e xdgEnv) applicationDirs() []string {
	dataDirs := e.allDataDirs()
	dirs := make([]string, 0, len(dataDirs))
	for _, d := range dataDirs {
		dirs = append(dirs, filepath.Join(d, "applications"))
	}
	return dirs
}

func (e xdgEnv) mimeDirs() []string {
	dataDirs := e.allDataDirs()
	dirs := make([]string, 0, len(dataDirs))
	for _, d := range dataDirs {
		dirs = append(dirs, filepath.Join(d, "mime"))
	}
	return dirs
}

func (e xdgEnv) currentDesktops() []string {
	raw := e.get("XDG_CURRENT_DESKTOP")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(raw, ":") {
		de := strings.ToLower(strings.TrimSpace(part))
		if de == "" || strings.ContainsAny(de, "/\\") || seen[de] {
			continue
		}
		seen[de] = true
		out = append(out, de)
	}
	return out
}

func (e xdgEnv) mimeappsTargetPath(desktop string) (string, error) {
	cfgHome, err := e.configHome()
	if err != nil {
		return "", err
	}
	de := strings.ToLower(strings.TrimSpace(desktop))
	if de == "" {
		return filepath.Join(cfgHome, "mimeapps.list"), nil
	}
	if strings.ContainsAny(de, "/\\") || de == "." || de == ".." {
		return "", fmt.Errorf("invalid desktop name %q", desktop)
	}
	return filepath.Join(cfgHome, de+"-mimeapps.list"), nil
}

func splitAbsPaths(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(raw, ":") {
		p := strings.TrimSpace(part)
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

type parsedDesktopEntry struct {
	app    domain.DesktopApp
	hidden bool
	typ    string
}

func parseDesktopFile(path, id string) (parsedDesktopEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return parsedDesktopEntry{}, err
	}
	defer func() { _ = f.Close() }()

	entry := parsedDesktopEntry{
		app: domain.DesktopApp{
			ID:        id,
			Path:      path,
			Installed: true,
		},
	}

	inDesktopEntry := false
	hasDesktopEntry := false

	scanner := bufio.NewScanner(f)
	// Allow long MimeType lines in desktop files (e.g. media players).
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := line[1 : len(line)-1]
			inDesktopEntry = (section == "Desktop Entry")
			if inDesktopEntry {
				hasDesktopEntry = true
			}
			continue
		}
		if !inDesktopEntry {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		switch key {
		case "Type":
			entry.typ = val
		case "Name":
			entry.app.Name = val
		case "Comment":
			entry.app.Comment = val
		case "Exec":
			entry.app.Exec = val
		case "TryExec":
			entry.app.TryExec = val
		case "MimeType":
			entry.app.MimeTypes = parseSemicolonList(val)
		case "NoDisplay":
			entry.app.NoDisplay = strings.EqualFold(val, "true")
		case "Hidden":
			entry.hidden = strings.EqualFold(val, "true")
		case "Terminal":
			entry.app.Terminal = strings.EqualFold(val, "true")
		}
	}
	if err := scanner.Err(); err != nil {
		return parsedDesktopEntry{}, err
	}
	if !hasDesktopEntry {
		return parsedDesktopEntry{}, fmt.Errorf("missing [Desktop Entry] section in %s", path)
	}
	if entry.app.Name == "" {
		entry.app.Name = id
	}
	return entry, nil
}

// scanDesktopApps scans XDG application directories in priority order.
// First occurrence of a desktop ID wins, and Hidden=true masks lower-priority duplicates.
func scanDesktopApps(env xdgEnv) (map[string]domain.DesktopApp, []domain.DesktopApp, error) {
	byID := make(map[string]domain.DesktopApp)
	seen := make(map[string]bool)

	for _, appDir := range env.applicationDirs() {
		info, err := os.Stat(appDir)
		if err != nil || !info.IsDir() {
			continue
		}
		walkErr := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				// Skip unreadable subdirectories/files gracefully.
				return nil //nolint:nilerr // skip unreadable or malformed desktop entries while walking XDG dirs
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".desktop") {
				return nil
			}
			rel, err := filepath.Rel(appDir, path)
			if err != nil {
				return nil //nolint:nilerr // skip unreadable or malformed desktop entries while walking XDG dirs
			}
			id := strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
			if seen[id] {
				return nil
			}
			parsed, err := parseDesktopFile(path, id)
			if err != nil {
				return nil //nolint:nilerr // skip unreadable or malformed desktop entries while walking XDG dirs
			}
			// Mark seen even when Hidden=true so lower-priority duplicates are masked.
			seen[id] = true
			if parsed.hidden {
				return nil
			}
			if parsed.typ != "" && parsed.typ != "Application" {
				return nil
			}
			byID[id] = parsed.app
			return nil
		})
		if walkErr != nil {
			return nil, nil, fmt.Errorf("scan desktop entries in %s: %w", appDir, walkErr)
		}
	}

	list := make([]domain.DesktopApp, 0, len(byID))
	for _, app := range byID {
		list = append(list, app)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ID < list[j].ID
	})
	return byID, list, nil
}

type mimeinfoEntry struct {
	desktopID string
	source    string
}

// readMimeinfoCache reads [MIME Cache] entries for mimeType across XDG application dirs in priority order.
func readMimeinfoCache(env xdgEnv, mimeType string) []mimeinfoEntry {
	var out []mimeinfoEntry
	seen := make(map[string]bool)

	for _, appDir := range env.applicationDirs() {
		cachePath := filepath.Join(appDir, "mimeinfo.cache")
		ids := parseMimeinfoCacheFile(cachePath, mimeType)
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, mimeinfoEntry{
				desktopID: id,
				source:    cachePath,
			})
		}
	}
	return out
}

func parseMimeinfoCacheFile(path, mimeType string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	inCache := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inCache = (line[1:len(line)-1] == "MIME Cache")
			continue
		}
		if !inCache {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if key != mimeType {
			continue
		}
		return parseSemicolonList(line[idx+1:])
	}
	return nil
}

func parseSemicolonList(val string) []string {
	var out []string
	seen := make(map[string]bool)
	for tok := range strings.SplitSeq(val, ";") {
		tok = strings.TrimSpace(tok)
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}
