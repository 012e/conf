package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds user preferences loaded from ~/.config/conf/config.toml.
type Config struct {
	Backends map[string]string            `json:"backends"`
	Aliases  map[string]map[string]string `json:"aliases"`
	Defaults map[string]string            `json:"defaults"`
}

// Default returns an empty initialized Config.
func Default() *Config {
	return &Config{
		Backends: map[string]string{},
		Aliases:  map[string]map[string]string{},
		Defaults: map[string]string{},
	}
}

// DefaultPath returns the XDG config file path for conf.
func DefaultPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "conf", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", "conf.toml")
	}
	return filepath.Join(home, ".config", "conf", "config.toml")
}

// BackendOverride returns the configured backend override for a domain, if any.
func (c *Config) BackendOverride(domain string) string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.Backends[domain])
}

// ResolveAlias maps an alias within a scope (e.g. "audio.sinks", "input.devices")
// to its configured target, returning the input unchanged if no alias exists.
func (c *Config) ResolveAlias(scope, name string) string {
	if c == nil || c.Aliases == nil {
		return name
	}
	if m, ok := c.Aliases[scope]; ok {
		if target, ok := m[name]; ok && target != "" {
			return target
		}
	}
	return name
}

// GetDefault returns a default setting for a key, or fallback if unset.
func (c *Config) GetDefault(key, fallback string) string {
	if c == nil || c.Defaults == nil {
		return fallback
	}
	if v := strings.TrimSpace(c.Defaults[key]); v != "" {
		return v
	}
	return fallback
}

// Load reads a TOML config file. A missing file returns Default() without error.
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		return nil, fmt.Errorf("open config %s: %w", path, err)
	}
	defer f.Close()

	return Parse(f)
}

// Parse parses a minimal TOML subset supporting [backends], [defaults],
// and [aliases.<scope>] tables with string key/value pairs and # comments.
func Parse(r io.Reader) (*Config, error) {
	cfg := Default()
	scanner := bufio.NewScanner(r)
	section := ""
	lineNo := 0

	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(stripComment(scanner.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		key, val, ok := splitKeyValue(line)
		if !ok {
			return nil, fmt.Errorf("config line %d: expected key = value, got %q", lineNo, line)
		}
		key = unquoteKey(key)
		val, err := parseValue(val)
		if err != nil {
			return nil, fmt.Errorf("config line %d: %w", lineNo, err)
		}

		switch {
		case section == "backends":
			cfg.Backends[key] = val
		case section == "defaults":
			cfg.Defaults[key] = val
		case strings.HasPrefix(section, "aliases."):
			scope := strings.TrimPrefix(section, "aliases.")
			if cfg.Aliases[scope] == nil {
				cfg.Aliases[scope] = map[string]string{}
			}
			cfg.Aliases[scope][key] = val
		case section == "":
			return nil, fmt.Errorf("config line %d: key %q outside of section", lineNo, key)
		default:
			// Ignore unknown sections for forward compatibility.
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return cfg, nil
}

// ParseString parses TOML config content from a string.
func ParseString(src string) (*Config, error) {
	return Parse(strings.NewReader(src))
}

// Template returns an example config.toml file.
func Template() string {
	return `# conf configuration
# Precedence: --backend flag > [backends] override > highest-priority passing Probe()

[backends]
# audio = "wpctl"     # wpctl | pactl | amixer
# display = "xrandr"  # xrandr
# input = "xinput"    # xinput
# power = "powerprofilesctl"
# net = "nmcli"
# bt = "bluetoothctl"
# notify = "dunstctl"

[defaults]
touchpad = "touchpad"
# backlight = "intel_backlight"

[aliases.audio_sinks]
# headset = "alsa_output.usb-Plantronics_Plantronics_Blackwire_3220_Series"
# speaker = "HiFi__Speaker__sink"

[aliases.audio_sources]
# mic = "HiFi__Mic1__source"

[aliases.input_devices]
# touchpad = "ELAN06FA:00 04F3:31BE Touchpad"
`
}

func stripComment(s string) string {
	inDouble := false
	inSingle := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inDouble && i+1 < len(s) {
			i++
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '#' && !inDouble && !inSingle {
			return s[:i]
		}
	}
	return s
}

func splitKeyValue(s string) (string, string, bool) {
	inDouble := false
	inSingle := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inDouble && i+1 < len(s) {
			i++
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '=' && !inDouble && !inSingle {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
		}
	}
	return "", "", false
}

func unquoteKey(k string) string {
	if len(k) >= 2 && ((k[0] == '"' && k[len(k)-1] == '"') || (k[0] == '\'' && k[len(k)-1] == '\'')) {
		return k[1 : len(k)-1]
	}
	return k
}

func parseValue(v string) (string, error) {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		u, err := strconv.Unquote(v)
		if err != nil {
			return "", fmt.Errorf("invalid string %s: %w", v, err)
		}
		return u, nil
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1], nil
	}
	return v, nil
}
