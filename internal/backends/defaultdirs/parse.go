package defaultdirs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// userDirsFile represents a parsed user-dirs.dirs file while preserving comments,
// blank lines, unknown assignments, and original ordering on edits.
type userDirsFile struct {
	lines   []string
	entries map[string]string
}

func newUserDirsFile() *userDirsFile {
	return &userDirsFile{
		entries: make(map[string]string),
	}
}

func parseUserDirs(data []byte) *userDirsFile {
	f := newUserDirsFile()
	if len(data) == 0 {
		return f
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	content = strings.TrimSuffix(content, "\n")
	f.lines = strings.Split(content, "\n")

	for _, line := range f.lines {
		if key, rawVal, ok := parseAssignmentLine(line); ok {
			f.entries[key] = rawVal
		}
	}
	return f
}

func parseAssignmentLine(line string) (key, rawVal string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	eq := strings.IndexByte(trimmed, '=')
	if eq <= 0 {
		return "", "", false
	}
	lhs := strings.TrimSpace(trimmed[:eq])
	if !strings.HasPrefix(lhs, "XDG_") || !strings.HasSuffix(lhs, "_DIR") {
		return "", "", false
	}
	keyPart := strings.TrimSuffix(strings.TrimPrefix(lhs, "XDG_"), "_DIR")
	canonical, err := normalizeKey(keyPart)
	if err != nil {
		return "", "", false
	}
	rhs := strings.TrimSpace(trimmed[eq+1:])
	if len(rhs) < 2 || rhs[0] != '"' {
		return "", "", false
	}
	inner, closed := extractDoubleQuoted(rhs[1:])
	if !closed {
		return "", "", false
	}
	return canonical, inner, true
}

// extractDoubleQuoted reads until the first unescaped closing double quote.
func extractDoubleQuoted(s string) (string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			trailing := strings.TrimSpace(s[i+1:])
			if trailing != "" && !strings.HasPrefix(trailing, "#") {
				return "", false
			}
			return s[:i], true
		}
	}
	return "", false
}

func unescapeShellDoubleQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\', '"', '$', '`':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapeShellDoubleQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '"', '$', '`':
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

const homeToken = "$HOME"

func expandUserDirValue(raw, homeDir string) (string, error) {
	if raw == homeToken {
		return filepath.Clean(homeDir), nil
	}
	if strings.HasPrefix(raw, "$HOME/") {
		suffix := unescapeShellDoubleQuoted(raw[len("$HOME/"):])
		return filepath.Clean(filepath.Join(homeDir, suffix)), nil
	}
	expanded := unescapeShellDoubleQuoted(raw)
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("user-dirs entry %q does not resolve to an absolute path", raw)
	}
	return filepath.Clean(expanded), nil
}

func formatUserDirRaw(absPath, homeDir string) string {
	cleanAbs := filepath.Clean(absPath)
	if homeDir != "" {
		cleanHome := filepath.Clean(homeDir)
		if cleanAbs == cleanHome {
			return homeToken
		}
		rel, err := filepath.Rel(cleanHome, cleanAbs)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "$HOME/" + escapeShellDoubleQuoted(filepath.ToSlash(rel))
		}
	}
	return escapeShellDoubleQuoted(cleanAbs)
}

func formatUserDirQuoted(absPath, homeDir string) string {
	return `"` + formatUserDirRaw(absPath, homeDir) + `"`
}

func readUserDirsFile(path string) (*userDirsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseUserDirs(data), nil
}

func (f *userDirsFile) set(key, quotedVal string) {
	newLine := fmt.Sprintf("XDG_%s_DIR=%s", key, quotedVal)
	var out []string
	replaced := false
	for _, line := range f.lines {
		if k, _, ok := parseAssignmentLine(line); ok && k == key {
			if !replaced {
				out = append(out, newLine)
				replaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if !replaced {
		out = append(out, newLine)
	}
	f.lines = out
	if inner, closed := extractDoubleQuoted(strings.TrimPrefix(quotedVal, `"`)); closed {
		f.entries[key] = inner
	}
}

func (f *userDirsFile) unset(key string) bool {
	if _, ok := f.entries[key]; !ok {
		return false
	}
	out := make([]string, 0, len(f.lines))
	removed := false
	for _, line := range f.lines {
		if k, _, ok := parseAssignmentLine(line); ok && k == key {
			removed = true
			continue
		}
		out = append(out, line)
	}
	f.lines = out
	delete(f.entries, key)
	return removed
}

func (f *userDirsFile) encode() []byte {
	if len(f.lines) == 0 {
		return []byte{}
	}
	return []byte(strings.Join(f.lines, "\n") + "\n")
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	perm := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	cleanup = false
	return nil
}
