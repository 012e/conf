package cursor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func checkDirWritable(dir string) error {
	clean := filepath.Clean(dir)
	for {
		info, err := os.Stat(clean)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s exists and is not a directory", clean)
			}
			tmp, err := os.CreateTemp(clean, ".conf-probe-*")
			if err != nil {
				return fmt.Errorf("%s is not writable: %w", clean, err)
			}
			name := tmp.Name()
			_ = tmp.Close()
			_ = os.Remove(name)
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", clean, err)
		}
		parent := filepath.Dir(clean)
		if parent == clean {
			return fmt.Errorf("cannot locate writable parent for %s", dir)
		}
		clean = parent
	}
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".conf-cursor-*.tmp")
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

func readINIValues(path, section string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	inSection := false
	targetHeader := "[" + section + "]"
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inSection = strings.EqualFold(trimmed, targetHeader)
			continue
		}
		if !inSection {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		values[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return values, nil
}

func updateINIFile(path, section string, updates map[string]string, order []string) error {
	var raw string
	if data, err := os.ReadFile(path); err == nil {
		raw = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	targetHeader := "[" + section + "]"
	var lines []string
	if raw != "" {
		lines = strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	}

	written := map[string]bool{}
	inSection := false
	sawSection := false
	sectionEnd := -1

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if inSection {
				sectionEnd = i
			}
			inSection = strings.EqualFold(trimmed, targetHeader)
			if inSection {
				sawSection = true
			}
			continue
		}
		if !inSection || trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		k, _, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if val, want := updates[key]; want {
			lines[i] = key + "=" + val
			written[key] = true
		}
	}

	var missing []string
	for _, k := range order {
		if !written[k] {
			if v, ok := updates[k]; ok {
				missing = append(missing, k+"="+v)
			}
		}
	}

	if len(missing) > 0 {
		switch {
		case !sawSection:
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
				lines = append(lines, "")
			}
			lines = append(lines, targetHeader)
			lines = append(lines, missing...)
		case sectionEnd >= 0:
			head := make([]string, 0, len(lines)+len(missing))
			head = append(head, lines[:sectionEnd]...)
			head = append(head, missing...)
			head = append(head, lines[sectionEnd:]...)
			lines = head
		default:
			lines = append(lines, missing...)
		}
	}

	content := strings.Join(lines, "\n") + "\n"
	return writeFileAtomic(path, []byte(content))
}

func readIconsDefault(path string) (string, error) {
	vals, err := readINIValues(path, "Icon Theme")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return vals["Inherits"], nil
}

func writeIconsDefault(path, theme string) error {
	return updateINIFile(path, "Icon Theme", map[string]string{
		"Inherits": theme,
	}, []string{"Inherits"})
}

func readGTKSettings(path string) (theme string, size int, err error) {
	vals, err := readINIValues(path, "Settings")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0, nil
		}
		return "", 0, err
	}
	theme = vals[gtkCursorThemeNameKey]
	if rawSize := vals[gtkCursorThemeSizeKey]; rawSize != "" {
		if n, convErr := strconv.Atoi(rawSize); convErr == nil && n > 0 {
			size = n
		}
	}
	return theme, size, nil
}

const (
	gtkCursorThemeNameKey = "gtk-cursor-theme-name"
	gtkCursorThemeSizeKey = "gtk-cursor-theme-size"
)

func writeGTKSettings(path, theme string, size int) error {
	return updateINIFile(path, "Settings", map[string]string{
		gtkCursorThemeNameKey: theme,
		gtkCursorThemeSizeKey: strconv.Itoa(size),
	}, []string{gtkCursorThemeNameKey, gtkCursorThemeSizeKey})
}

func readXresources(path string) (theme string, size int, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0, nil
		}
		return "", 0, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		switch key {
		case "Xcursor.theme":
			theme = val
		case "Xcursor.size":
			if n, convErr := strconv.Atoi(val); convErr == nil && n > 0 {
				size = n
			}
		}
	}
	return theme, size, nil
}

func writeXresources(path, theme string, size int) error {
	var raw string
	if data, err := os.ReadFile(path); err == nil {
		raw = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var lines []string
	if raw != "" {
		lines = strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	}

	wroteTheme := false
	wroteSize := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, _, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Xcursor.theme":
			lines[i] = "Xcursor.theme: " + theme
			wroteTheme = true
		case "Xcursor.size":
			lines[i] = "Xcursor.size: " + strconv.Itoa(size)
			wroteSize = true
		}
	}
	if !wroteTheme {
		lines = append(lines, "Xcursor.theme: "+theme)
	}
	if !wroteSize {
		lines = append(lines, "Xcursor.size: "+strconv.Itoa(size))
	}

	content := strings.Join(lines, "\n") + "\n"
	return writeFileAtomic(path, []byte(content))
}

func fileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return !info.IsDir(), nil
}

func writeXsettingsd(path, theme string, size int) error {
	var raw string
	if data, err := os.ReadFile(path); err == nil {
		raw = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var lines []string
	if raw != "" {
		lines = strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	}

	wroteTheme := false
	wroteSize := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "Gtk/CursorThemeName":
			lines[i] = "Gtk/CursorThemeName " + strconv.Quote(theme)
			wroteTheme = true
		case "Gtk/CursorThemeSize":
			lines[i] = "Gtk/CursorThemeSize " + strconv.Itoa(size)
			wroteSize = true
		}
	}
	if !wroteTheme {
		lines = append(lines, "Gtk/CursorThemeName "+strconv.Quote(theme))
	}
	if !wroteSize {
		lines = append(lines, "Gtk/CursorThemeSize "+strconv.Itoa(size))
	}

	content := strings.Join(lines, "\n") + "\n"
	return writeFileAtomic(path, []byte(content))
}

func writeGTK2Settings(path, theme string, size int) error {
	var raw string
	if data, err := os.ReadFile(path); err == nil {
		raw = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var lines []string
	if raw != "" {
		lines = strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	}

	wroteTheme := false
	wroteSize := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, _, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case gtkCursorThemeNameKey:
			lines[i] = gtkCursorThemeNameKey + "=" + strconv.Quote(theme)
			wroteTheme = true
		case gtkCursorThemeSizeKey:
			lines[i] = gtkCursorThemeSizeKey + "=" + strconv.Itoa(size)
			wroteSize = true
		}
	}
	if !wroteTheme {
		lines = append(lines, gtkCursorThemeNameKey+"="+strconv.Quote(theme))
	}
	if !wroteSize {
		lines = append(lines, gtkCursorThemeSizeKey+"="+strconv.Itoa(size))
	}

	content := strings.Join(lines, "\n") + "\n"
	return writeFileAtomic(path, []byte(content))
}
