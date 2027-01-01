// Package inifile edits the key=value files that desktops own, such as QSettings and
// GLib key files, without disturbing comments, ordering or unknown keys.
package inifile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"conf/internal/fsx"
)

// File is one parsed file. Values are raw: encode and decode them for the file's dialect.
type File struct {
	lines []string
}

// Load reads path. A missing file is an empty File.
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(data)), nil
}

// Parse returns the File holding content.
func Parse(content string) *File {
	content = strings.TrimSuffix(content, "\n")
	if content == "" {
		return &File{}
	}
	return &File{lines: strings.Split(content, "\n")}
}

func header(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return "", false
	}
	return s[1 : len(s)-1], true
}

func entry(line string) (key, value string, ok bool) {
	s := strings.TrimSpace(line)
	if s == "" || s[0] == '#' || s[0] == ';' {
		return "", "", false
	}
	key, value, ok = strings.Cut(s, "=")
	return strings.TrimSpace(key), strings.TrimSpace(value), ok
}

// find returns the line holding the last definition of key, or -1, and where a new one belongs.
func (f *File) find(section, key string) (line, insert int) {
	line, insert = -1, -1
	current := ""
	for i, l := range f.lines {
		if name, ok := header(l); ok {
			current = name
			if current == section {
				insert = i + 1
			}
			continue
		}
		if current != section {
			continue
		}
		if k, _, ok := entry(l); ok {
			insert = i + 1
			if k == key {
				line = i
			}
		}
	}
	return line, insert
}

// Lookup returns the raw value of key in section.
func (f *File) Lookup(section, key string) (string, bool) {
	i, _ := f.find(section, key)
	if i < 0 {
		return "", false
	}
	_, value, _ := entry(f.lines[i])
	return value, true
}

// Set writes the raw value of key, adding the key and its section when needed.
func (f *File) Set(section, key, value string) {
	line := key + "=" + value
	i, insert := f.find(section, key)
	switch {
	case i >= 0:
		f.lines[i] = line
	case insert >= 0:
		f.lines = slices.Insert(f.lines, insert, line)
	default:
		if len(f.lines) > 0 && f.lines[len(f.lines)-1] != "" {
			f.lines = append(f.lines, "")
		}
		f.lines = append(f.lines, "["+section+"]", line)
	}
}

// Save replaces path with the file's content.
func (f *File) Save(path string) error {
	data := ""
	if len(f.lines) > 0 {
		data = strings.Join(f.lines, "\n") + "\n"
	}
	return fsx.WriteAtomic(path, []byte(data))
}

// Stack is one setting file read from several XDG directories, highest priority first.
type Stack []*File

// LoadStack reads the file called name under each of dirs, given in priority order.
func LoadStack(dirs []string, name string) (Stack, error) {
	stack := make(Stack, 0, len(dirs))
	for _, dir := range dirs {
		f, err := Load(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		stack = append(stack, f)
	}
	return stack, nil
}

// Lookup returns the raw value from the highest priority file that defines key.
func (s Stack) Lookup(section, key string) (string, bool) {
	for _, f := range s {
		if v, ok := f.Lookup(section, key); ok {
			return v, true
		}
	}
	return "", false
}

// ConfigDirs returns the XDG configuration directories in priority order, the user's first.
func ConfigDirs(getenv func(string) string, home func() (string, error)) ([]string, error) {
	user := getenv("XDG_CONFIG_HOME")
	if user == "" {
		h, err := home()
		if err != nil {
			return nil, err
		}
		user = filepath.Join(h, ".config")
	}
	system := getenv("XDG_CONFIG_DIRS")
	if system == "" {
		system = "/etc/xdg"
	}
	dirs := []string{user}
	for _, dir := range filepath.SplitList(system) {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}
