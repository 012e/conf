package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/viper"

	"conf/internal/domain"
)

// DefaultAuditMaxEntries is the default maximum number of entries retained in the audit log.
const DefaultAuditMaxEntries = 1000

// Config file and environment variable settings.
const (
	EnvPrefix        = "CONF"
	appDirName       = "conf"
	configFileName   = "config.toml"
	fallbackFileName = "conf.toml"
	configTypeTOML   = "toml"
	envXDGConfigHome = "XDG_CONFIG_HOME"
)

// Alias scope names used under [aliases.<scope>].
const (
	AliasAudioOutputs = "audio_outputs"
	AliasAudioInputs  = "audio_inputs"
	AliasInputDevices = "input_devices"
	AliasDefaultApps  = "default_apps"
	AliasDefaultDirs  = "default_dirs"
	AliasBackgrounds  = "backgrounds"
	AliasCursors      = "cursors"
)

// Default setting keys used under [defaults].
const (
	DefaultBacklight      = "backlight"
	DefaultBattery        = "battery"
	DefaultBackgroundMode = "background_mode"
	DefaultCursorSize     = "cursor_size"
)

// Audit configuration keys and environment variable overrides.
const (
	keyAuditEnabled      = "audit.enabled"
	keyAuditPath         = "audit.path"
	keyAuditIncludeReads = "audit.include_reads"
	keyAuditMaxEntries   = "audit.max_entries"

	envAuditEnabled      = "CONF_AUDIT_ENABLED"
	envAuditPath         = "CONF_AUDIT_PATH"
	envAuditIncludeReads = "CONF_AUDIT_INCLUDE_READS"
	envAuditMaxEntries   = "CONF_AUDIT_MAX_ENTRIES"
)

// AuditConfig controls command-level audit logging.
type AuditConfig struct {
	Enabled      bool   `mapstructure:"enabled" json:"enabled"`
	Path         string `mapstructure:"path" json:"path"`
	IncludeReads bool   `mapstructure:"include_reads" json:"include_reads"`
	MaxEntries   int    `mapstructure:"max_entries" json:"max_entries"`
}

// DefaultAuditConfig returns the default audit logging configuration.
func DefaultAuditConfig() AuditConfig {
	return AuditConfig{
		Enabled:    true,
		MaxEntries: DefaultAuditMaxEntries,
	}
}

// Config holds user preferences loaded via Viper from ~/.config/conf/config.toml
// (or any TOML/YAML/JSON file specified via --config) and CONF_* environment variables.
type Config struct {
	Backends map[string]string            `mapstructure:"backends" json:"backends"`
	Aliases  map[string]map[string]string `mapstructure:"aliases" json:"aliases"`
	Defaults map[string]string            `mapstructure:"defaults" json:"defaults"`
	Audit    AuditConfig                  `mapstructure:"audit" json:"audit"`
}

// Default returns an empty initialized Config.
func Default() *Config {
	return &Config{
		Backends: map[string]string{},
		Aliases:  map[string]map[string]string{},
		Defaults: map[string]string{},
		Audit:    DefaultAuditConfig(),
	}
}

// DefaultPath returns the XDG config file path for conf.
func DefaultPath() string {
	if xdg := os.Getenv(envXDGConfigHome); xdg != "" {
		return filepath.Join(xdg, appDirName, configFileName)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", fallbackFileName)
	}
	return filepath.Join(home, ".config", appDirName, configFileName)
}

// BackendOverride returns the configured backend override for a domain, if any.
func (c *Config) BackendOverride(domain string) string {
	if c == nil || c.Backends == nil {
		return ""
	}
	lower := strings.ToLower(domain)
	if v := strings.TrimSpace(c.Backends[lower]); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.Backends[domain]); v != "" {
		return v
	}
	if alt := strings.ReplaceAll(lower, "-", "_"); alt != lower {
		if v := strings.TrimSpace(c.Backends[alt]); v != "" {
			return v
		}
	}
	if alt := strings.ReplaceAll(lower, "_", "-"); alt != lower {
		if v := strings.TrimSpace(c.Backends[alt]); v != "" {
			return v
		}
	}
	return ""
}

// ResolveAlias maps an alias within a scope (e.g. "audio_outputs", "default_apps")
// to its configured target, returning the input unchanged if no alias exists.
func (c *Config) ResolveAlias(scope, name string) string {
	if c == nil || c.Aliases == nil {
		return name
	}
	if m, ok := c.Aliases[strings.ToLower(scope)]; ok {
		if target, ok := m[strings.ToLower(name)]; ok && target != "" {
			return target
		}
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
	if v := strings.TrimSpace(c.Defaults[strings.ToLower(key)]); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.Defaults[key]); v != "" {
		return v
	}
	return fallback
}

// knownDomains lists the canonical domain names registered by internal/app.
var knownDomains = []string{
	domain.DomainAudio,
	domain.DomainDisplay,
	domain.DomainBacklight,
	domain.DomainSession,
	domain.DomainScreenOff,
	domain.DomainSleep,
	domain.DomainPower,
	domain.DomainBattery,
	domain.DomainBluetooth,
	domain.DomainWifi,
	domain.DomainNotify,
	domain.DomainDefaultApps,
	domain.DomainDefaultDirs,
	domain.DomainBackground,
	domain.DomainCursor,
	domain.DomainColorScheme,
}
var knownDefaults = []string{DefaultBacklight, DefaultBattery, DefaultBackgroundMode, DefaultCursorSize}

// KnownDomains returns a copy of the built-in domain names bound by Load and Parse.
func KnownDomains() []string {
	out := make([]string, len(knownDomains))
	copy(out, knownDomains)
	return out
}

// LoadOptions configures environment variable bindings and file requirements for LoadWithOptions.
type LoadOptions struct {
	Domains     []string
	Defaults    []string
	RequireFile bool
}

func newViper(domains, defaults []string) *viper.Viper {
	v := viper.New()
	v.SetEnvPrefix(EnvPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	v.AutomaticEnv()
	v.SetDefault(keyAuditEnabled, true)
	v.SetDefault(keyAuditPath, "")
	v.SetDefault(keyAuditIncludeReads, false)
	v.SetDefault(keyAuditMaxEntries, DefaultAuditMaxEntries)
	for _, key := range []string{keyAuditEnabled, keyAuditPath, keyAuditIncludeReads, keyAuditMaxEntries} {
		_ = v.BindEnv(key)
	}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		_ = v.BindEnv("backends." + d)
	}
	for _, k := range defaults {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		_ = v.BindEnv("defaults." + k)
	}
	return v
}

func decodeViper(v *viper.Viper) (*Config, error) {
	cfg := Default()
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if cfg.Backends == nil {
		cfg.Backends = map[string]string{}
	}
	if cfg.Aliases == nil {
		cfg.Aliases = map[string]map[string]string{}
	}
	if cfg.Defaults == nil {
		cfg.Defaults = map[string]string{}
	}
	return cfg, nil
}

// Load reads config from path via Viper using the built-in known domains.
// A missing default file returns Default() without error.
// Explicit config extensions (.toml, .yaml, .yml, .json) are inferred automatically by Viper.
func Load(path string) (*Config, error) {
	return LoadWithDomains(path, knownDomains)
}

// LoadWithDomains reads config from path via Viper and binds CONF_BACKENDS_<DOMAIN>
// environment variables for the provided domains (lowercased), plus built-in defaults.
// A missing file returns defaults (with env overrides applied) without error.
// Explicit config extensions (.toml, .yaml, .yml, .json) are inferred automatically by Viper.
func LoadWithDomains(path string, domains []string) (*Config, error) {
	return LoadWithOptions(path, LoadOptions{
		Domains:  domains,
		Defaults: knownDefaults,
	})
}

// LoadWithOptions reads config from path via Viper using explicit domain and default
// environment variable bindings. If opts.Defaults is nil, the built-in defaults are bound.
func LoadWithOptions(path string, opts LoadOptions) (*Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	defaults := opts.Defaults
	if defaults == nil {
		defaults = knownDefaults
	}
	v := newViper(opts.Domains, defaults)
	v.SetConfigFile(path)
	if filepath.Ext(path) == "" {
		v.SetConfigType(configTypeTOML)
	}

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !opts.RequireFile && (errors.Is(err, os.ErrNotExist) || errors.As(err, &notFound)) {
			return decodeViper(v)
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	return decodeViper(v)
}

// Parse reads TOML config content from r via Viper.
func Parse(r io.Reader) (*Config, error) {
	v := newViper(knownDomains, knownDefaults)
	v.SetConfigType(configTypeTOML)
	if err := v.ReadConfig(r); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return decodeViper(v)
}

// ParseString parses TOML config content from a string via Viper.
func ParseString(src string) (*Config, error) {
	return Parse(strings.NewReader(src))
}

// ApplyAuditEnv overlays CONF_AUDIT_* environment variables onto base.
// Useful when config file loading is skipped (e.g. conf config init).
func ApplyAuditEnv(base AuditConfig) AuditConfig {
	out := base
	if v, ok := os.LookupEnv(envAuditEnabled); ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			out.Enabled = b
		}
	}
	if v, ok := os.LookupEnv(envAuditPath); ok {
		out.Path = v
	}
	if v, ok := os.LookupEnv(envAuditIncludeReads); ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			out.IncludeReads = b
		}
	}
	if v, ok := os.LookupEnv(envAuditMaxEntries); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			out.MaxEntries = n
		}
	}
	return out
}

// Template returns an example config.toml file.
func Template() string {
	return `# conf configuration (loaded by Viper; env overrides use CONF_*)
# Precedence: --backend flag > [backends] override > highest-priority passing Probe()

[backends]
# audio = "wpctl"     # wpctl | pactl | amixer
# display = "xrandr"          # mutter | muffin | deepin | kscreen | wlr-randr | xrandr
# backlight = "logind"        # logind | sysfs | xrandr
# session = "xset"            # cinnamon | mate | xfce | lxqt | deepin | xscreensaver | kscreenlocker | xset | swayidle | xss-lock (screensaver)
# screen-off = "xset"         # gsettings | cinnamon | mate | xfce | lxqt | cosmic | deepin | xscreensaver | powerdevil | xset | swayidle
# sleep = "powerdevil"        # gsettings | cinnamon | mate | unity | xfce | lxqt | cosmic | deepin | powerdevil | swayidle | xidlehook | xautolock
# power = "powerprofilesctl"
# battery = "sysfs"           # sysfs | upower
# bluetooth = "bluez"         # bluez | bluetoothctl
# wifi = "networkmanager"     # networkmanager | iwd
# notify = "dunstctl"         # gsettings | cinnamon | mate | pantheon | budgie | xfce | lxqt | cosmic | deepin | plasma | dunstctl | swaync
# default-apps = "mimeapps"   # mimeapps | xdg-mime
# default-dirs = "user-dirs"  # user-dirs | xdg-user-dirs
# background = "feh"          # plasma | gsettings | cinnamon | mate | xfce | lxqt | lxde | cosmic | deepin | enlightenment | swww | feh | xwallpaper
# cursor = "xcursor"          # plasma | gsettings | cinnamon | mate | xfce | lxqt | lxde | cosmic | deepin | xcursor
# color-scheme = "gsettings"  # plasma | gsettings | xapp | pantheon | xfce | lxde | cosmic | deepin | enlightenment

[defaults]
# backlight = "intel_backlight"  # sysfs/logind device or xrandr output name
# battery = "BAT0"               # default battery name for 'power battery get'
# background_mode = "fill"       # fill | fit | stretch | center | tile | span
# cursor_size = "24"

[aliases.audio_outputs]
# speakers / headphones
# headset = "alsa_output.usb-Plantronics_Plantronics_Blackwire_3220_Series"
# speaker = "HiFi__Speaker__sink"

[aliases.audio_inputs]
# microphones
# mic = "HiFi__Mic1__source"

[aliases.default_apps]
# zen = "app.zen_browser.zen.desktop"
# zathura = "org.pwmt.zathura.desktop"

[aliases.default_dirs]
# dl = "download"

[aliases.backgrounds]
# nord = "~/Pictures/wallpapers/nord.png"

[aliases.cursors]
# bibata = "Bibata-Modern-Classic"

[audit]
# enabled = true
# path = ""              # defaults to $XDG_STATE_HOME/conf/audit.jsonl
# include_reads = false  # also log read-only commands (get/list/doctor)
# max_entries = 1000     # 0 keeps unlimited entries
`
}
