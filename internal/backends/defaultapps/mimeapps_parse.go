package defaultapps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	sectionDefaultApps = "Default Applications"
	sectionAddedAssoc  = "Added Associations"
	sectionRemoved     = "Removed Associations"
)

// mimeappsFile represents a parsed mimeapps.list file while preserving comments,
// blank lines, unknown sections, and original ordering on edits.
type mimeappsFile struct {
	lines    []string
	defaults map[string][]string
	added    map[string][]string
	removed  map[string][]string
}

func newMimeappsFile() *mimeappsFile {
	return &mimeappsFile{
		defaults: make(map[string][]string),
		added:    make(map[string][]string),
		removed:  make(map[string][]string),
	}
}

func parseMimeapps(data []byte) *mimeappsFile {
	f := newMimeappsFile()
	if len(data) == 0 {
		return f
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	content = strings.TrimSuffix(content, "\n")
	f.lines = strings.Split(content, "\n")

	section := ""
	for _, line := range f.lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = trimmed[1 : len(trimmed)-1]
			continue
		}
		idx := strings.IndexByte(trimmed, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		val := strings.TrimSpace(trimmed[idx+1:])
		if key == "" {
			continue
		}
		ids := parseSemicolonList(val)
		switch section {
		case sectionDefaultApps:
			f.defaults[key] = ids
		case sectionAddedAssoc:
			f.added[key] = appendUniqueStrings(f.added[key], ids...)
		case sectionRemoved:
			f.removed[key] = appendUniqueStrings(f.removed[key], ids...)
		}
	}
	return f
}

func readMimeappsFile(path string) (*mimeappsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseMimeapps(data), nil
}

func formatDesktopIDs(ids []string) string {
	return strings.Join(ids, ";") + ";"
}

// setDefault sets mimeType under [Default Applications], updating in place if present,
// appending inside [Default Applications] if the section exists, or adding the section at the end.
func (f *mimeappsFile) setDefault(mimeType string, ids []string) {
	newLine := mimeType + "=" + formatDesktopIDs(ids)

	secStart := -1
	secEnd := len(f.lines)
	section := ""

	var matchIndices []int
	for i, line := range f.lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if section == sectionDefaultApps && secStart >= 0 && secEnd == len(f.lines) {
				secEnd = i
			}
			section = trimmed[1 : len(trimmed)-1]
			if section == sectionDefaultApps && secStart < 0 {
				secStart = i
			}
			continue
		}
		if section != sectionDefaultApps {
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if idx := strings.IndexByte(trimmed, '='); idx > 0 {
			key := strings.TrimSpace(trimmed[:idx])
			if key == mimeType {
				matchIndices = append(matchIndices, i)
			}
		}
	}

	switch {
	case len(matchIndices) > 0:
		// Replace first match in place and remove any duplicate lines for the same key.
		f.lines[matchIndices[0]] = newLine
		if len(matchIndices) > 1 {
			drop := make(map[int]bool, len(matchIndices)-1)
			for _, idx := range matchIndices[1:] {
				drop[idx] = true
			}
			kept := make([]string, 0, len(f.lines)-len(drop))
			for i, l := range f.lines {
				if !drop[i] {
					kept = append(kept, l)
				}
			}
			f.lines = kept
		}
	case secStart >= 0:
		// Insert after the last non-blank line in [Default Applications].
		insertAt := secEnd
		for insertAt > secStart+1 && strings.TrimSpace(f.lines[insertAt-1]) == "" {
			insertAt--
		}
		updated := make([]string, 0, len(f.lines)+1)
		updated = append(updated, f.lines[:insertAt]...)
		updated = append(updated, newLine)
		updated = append(updated, f.lines[insertAt:]...)
		f.lines = updated
	default:
		if len(f.lines) > 0 && strings.TrimSpace(f.lines[len(f.lines)-1]) != "" {
			f.lines = append(f.lines, "")
		}
		f.lines = append(f.lines, "["+sectionDefaultApps+"]", newLine)
	}

	cp := make([]string, len(ids))
	copy(cp, ids)
	f.defaults[mimeType] = cp
}

// unsetDefault removes mimeType from [Default Applications], returning true if it existed.
func (f *mimeappsFile) unsetDefault(mimeType string) bool {
	section := ""
	removed := false
	kept := make([]string, 0, len(f.lines))

	for _, line := range f.lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = trimmed[1 : len(trimmed)-1]
			kept = append(kept, line)
			continue
		}
		if section == sectionDefaultApps && trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
			if idx := strings.IndexByte(trimmed, '='); idx > 0 {
				key := strings.TrimSpace(trimmed[:idx])
				if key == mimeType {
					removed = true
					continue
				}
			}
		}
		kept = append(kept, line)
	}

	if removed {
		f.lines = kept
		delete(f.defaults, mimeType)
	}
	return removed
}

func (f *mimeappsFile) encode() []byte {
	if len(f.lines) == 0 {
		return nil
	}
	return []byte(strings.Join(f.lines, "\n") + "\n")
}

// writeFileAtomic writes data to path atomically via a temp file in the target directory.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".mimeapps-*.tmp")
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
		return fmt.Errorf("write temp file %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("chmod temp file %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmpName, path, err)
	}
	cleanup = false
	return nil
}

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst)+len(items))
	for _, s := range dst {
		seen[s] = true
	}
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			dst = append(dst, s)
		}
	}
	return dst
}
