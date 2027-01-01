// Package cosmicconfig reads and writes cosmic-config, the settings store of the COSMIC
// desktop: one RON file per key, which COSMIC's components watch for changes.
package cosmicconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"conf/internal/fsx"
)

// Component is the config of one COSMIC component, such as com.system76.CosmicIdle.
// Every component used here is at config version 1.
type Component struct {
	user   string
	system []string
}

// Open returns the component id. A nil getenv means os.Getenv.
func Open(getenv func(string) string, id string) Component {
	if getenv == nil {
		getenv = os.Getenv
	}
	rel := filepath.Join("cosmic", id, "v1")
	var c Component
	home := getenv("HOME")
	configHome := getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configHome) && home != "" {
		configHome = filepath.Join(home, ".config")
	}
	if configHome != "" {
		c.user = filepath.Join(configHome, rel)
	}
	dataHome := getenv("XDG_DATA_HOME")
	if dataHome == "" && home != "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs := getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	for _, dir := range append([]string{dataHome}, strings.Split(dataDirs, ":")...) {
		if filepath.IsAbs(dir) {
			c.system = append(c.system, filepath.Join(dir, rel))
		}
	}
	return c
}

// Exists reports whether COSMIC or the user has a config directory for the component.
func (c Component) Exists() bool {
	for _, dir := range append([]string{c.user}, c.system...) {
		if fi, err := os.Stat(dir); dir != "" && err == nil && fi.IsDir() {
			return true
		}
	}
	return false
}

// Read returns the raw RON value of key: the user's, else the system default. The second
// result is false when neither is set.
func (c Component) Read(key string) (string, bool, error) {
	for _, dir := range append([]string{c.user}, c.system...) {
		if dir == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, key))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		return strings.TrimSpace(string(data)), true, nil
	}
	return "", false, nil
}

// Write sets the user's value of key to the raw RON value.
func (c Component) Write(key, value string) error {
	if c.user == "" {
		return errors.New("cannot find the config directory: HOME is unset")
	}
	if key == "" || key != filepath.Base(key) {
		return fmt.Errorf("invalid argument: invalid COSMIC config key %q", key)
	}
	return fsx.WriteAtomic(filepath.Join(c.user, key), []byte(value))
}
