package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"conf/internal/config"
)

func TestParseString(t *testing.T) {
	t.Parallel()
	src := `
# top comment
[backends]
audio = "pactl" # inline comment
display = 'xrandr'

[defaults]
touchpad = "ELAN06FA"

[aliases.audio_outputs]
speakers = "alsa_output.pci-0000_00_1f.3.analog-stereo"
headset = "alsa_output.usb-Plantronics#1"
`
	cfg, err := config.ParseString(src)
	if err != nil {
		t.Fatalf("ParseString failed: %v", err)
	}
	if cfg.BackendOverride("audio") != "pactl" {
		t.Fatalf("expected audio=pactl, got %q", cfg.BackendOverride("audio"))
	}
	if cfg.BackendOverride("display") != "xrandr" {
		t.Fatalf("expected display=xrandr, got %q", cfg.BackendOverride("display"))
	}
	if cfg.GetDefault("touchpad", "fallback") != "ELAN06FA" {
		t.Fatalf("unexpected touchpad default: %q", cfg.GetDefault("touchpad", "fallback"))
	}
	if got := cfg.ResolveAlias("audio_outputs", "speakers"); got != "alsa_output.pci-0000_00_1f.3.analog-stereo" {
		t.Fatalf("unexpected audio_outputs alias: %q", got)
	}
	if got := cfg.ResolveAlias("audio_outputs", "headset"); got != "alsa_output.usb-Plantronics#1" {
		t.Fatalf("unexpected alias (hash inside quotes should not strip): %q", got)
	}
	if got := cfg.ResolveAlias("audio_outputs", "unknown"); got != "unknown" {
		t.Fatalf("expected unmatched alias to pass through, got %q", got)
	}
}

func TestParseInvalidTOML(t *testing.T) {
	t.Parallel()
	if _, err := config.ParseString(`[backends\naudio = `); err == nil {
		t.Fatalf("expected error for invalid TOML")
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("CONF_BACKENDS_AUDIO", "pactl")
	t.Setenv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight")
	cfg, err := config.Load(t.TempDir() + "/missing.toml")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.BackendOverride("audio") != "pactl" {
		t.Fatalf("expected audio override pactl from env, got %q", cfg.BackendOverride("audio"))
	}
	if cfg.GetDefault("backlight", "") != "intel_backlight" {
		t.Fatalf("expected backlight default intel_backlight from env, got %q", cfg.GetDefault("backlight", ""))
	}
}

func TestLoadWithDomains(t *testing.T) {
	t.Setenv("CONF_BACKENDS_CUSTOM", "mybackend")
	t.Setenv("CONF_BACKENDS_SESSION", "xset")
	cfg, err := config.LoadWithDomains(t.TempDir()+"/missing.toml", []string{"CUSTOM", " session "})
	if err != nil {
		t.Fatalf("LoadWithDomains failed: %v", err)
	}
	if got := cfg.BackendOverride("custom"); got != "mybackend" {
		t.Fatalf("expected custom override mybackend from env, got %q", got)
	}
	if got := cfg.BackendOverride("session"); got != "xset" {
		t.Fatalf("expected session override xset from env, got %q", got)
	}

	// Built-in Load should also bind all known domains.
	t.Setenv("CONF_BACKENDS_BACKLIGHT", "blctl")
	t.Setenv("CONF_BACKENDS_BLUETOOTH", "bluetoothctl")
	cfg, err = config.Load(t.TempDir() + "/missing.toml")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := cfg.BackendOverride("session"); got != "xset" {
		t.Fatalf("expected session override xset, got %q", got)
	}
	if got := cfg.BackendOverride("backlight"); got != "blctl" {
		t.Fatalf("expected backlight override blctl, got %q", got)
	}
	if got := cfg.BackendOverride("bluetooth"); got != "bluetoothctl" {
		t.Fatalf("expected bluetooth override bluetoothctl, got %q", got)
	}
}

func TestMixedCaseKeyLookup(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		Backends: map[string]string{
			"Audio": "pactl",
		},
		Defaults: map[string]string{
			"TouchPad": "ELAN06FA",
		},
	}
	if got := cfg.BackendOverride("Audio"); got != "pactl" {
		t.Fatalf("expected Audio=pactl, got %q", got)
	}
	if got := cfg.GetDefault("TouchPad", "fallback"); got != "ELAN06FA" {
		t.Fatalf("expected TouchPad=ELAN06FA, got %q", got)
	}
	if got := cfg.BackendOverride("Missing"); got != "" {
		t.Fatalf("expected empty override for missing domain, got %q", got)
	}
	if got := cfg.GetDefault("Missing", "fallback"); got != "fallback" {
		t.Fatalf("expected fallback for missing default, got %q", got)
	}
}

func TestLoadWithOptions(t *testing.T) {
	t.Setenv("CONF_BACKENDS_CUSTOM", "custom-backend")
	t.Setenv("CONF_DEFAULTS_BRIGHTNESS", "amdgpu_bl0")
	t.Setenv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight")

	// Explicit Defaults binds custom defaults; Domains binds custom domains.
	cfg, err := config.LoadWithOptions(t.TempDir()+"/missing.toml", config.LoadOptions{
		Domains:  []string{"custom"},
		Defaults: []string{"brightness"},
	})
	if err != nil {
		t.Fatalf("LoadWithOptions failed: %v", err)
	}
	if got := cfg.BackendOverride("custom"); got != "custom-backend" {
		t.Fatalf("expected custom backend override, got %q", got)
	}
	if got := cfg.GetDefault("brightness", ""); got != "amdgpu_bl0" {
		t.Fatalf("expected brightness default amdgpu_bl0, got %q", got)
	}

	// Nil Defaults falls back to built-in defaults.
	cfg, err = config.LoadWithOptions(t.TempDir()+"/missing.toml", config.LoadOptions{
		Domains: []string{"custom"},
	})
	if err != nil {
		t.Fatalf("LoadWithOptions(nil defaults) failed: %v", err)
	}
	if got := cfg.GetDefault("backlight", ""); got != "intel_backlight" {
		t.Fatalf("expected built-in backlight default intel_backlight, got %q", got)
	}
}

func TestLoadWithOptionsRequireFile(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing.toml")
	_, err := config.LoadWithOptions(missing, config.LoadOptions{
		Domains:     config.KnownDomains(),
		RequireFile: true,
	})
	if err == nil {
		t.Fatalf("expected error for missing file when RequireFile is true")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got: %v", err)
	}

	// RequireFile: false still returns defaults without error.
	if _, err := config.LoadWithOptions(missing, config.LoadOptions{
		Domains:     config.KnownDomains(),
		RequireFile: false,
	}); err != nil {
		t.Fatalf("expected nil error when RequireFile is false, got: %v", err)
	}

	existing := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(existing, []byte("[backends]\naudio = \"pactl\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithOptions(existing, config.LoadOptions{
		Domains:     config.KnownDomains(),
		RequireFile: true,
	})
	if err != nil {
		t.Fatalf("expected existing file to load with RequireFile=true, got: %v", err)
	}
	if got := cfg.BackendOverride("audio"); got != "pactl" {
		t.Fatalf("expected audio=pactl, got %q", got)
	}
}

func TestDefaultAppsConfig(t *testing.T) {
	if !slices.Contains(config.KnownDomains(), "default-apps") {
		t.Fatalf("expected KnownDomains() to include default-apps, got %v", config.KnownDomains())
	}

	t.Run("env override", func(t *testing.T) {
		t.Setenv("CONF_BACKENDS_DEFAULT_APPS", "xdg-mime")
		cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if got := cfg.BackendOverride("default-apps"); got != "xdg-mime" {
			t.Fatalf("expected default-apps=xdg-mime from env, got %q", got)
		}
	})

	t.Run("toml hyphenated backend key", func(t *testing.T) {
		cfg, err := config.ParseString("[backends]\ndefault-apps = \"mimeapps\"\n")
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfg.BackendOverride("default-apps"); got != "mimeapps" {
			t.Fatalf("expected default-apps=mimeapps, got %q", got)
		}
		if got := cfg.BackendOverride("default_apps"); got != "mimeapps" {
			t.Fatalf("expected default_apps=mimeapps fallback, got %q", got)
		}
	})

	t.Run("toml underscored backend key", func(t *testing.T) {
		cfg, err := config.ParseString("[backends]\ndefault_apps = \"xdg-mime\"\n")
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfg.BackendOverride("default-apps"); got != "xdg-mime" {
			t.Fatalf("expected default-apps=xdg-mime, got %q", got)
		}
	})

	t.Run("aliases default_apps", func(t *testing.T) {
		src := `
[aliases.default_apps]
zen = "app.zen_browser.zen.desktop"
zathura = "org.pwmt.zathura.desktop"
`
		cfg, err := config.ParseString(src)
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfg.ResolveAlias("default_apps", "zen"); got != "app.zen_browser.zen.desktop" {
			t.Fatalf("expected zen alias, got %q", got)
		}
		if got := cfg.ResolveAlias("default_apps", "zathura"); got != "org.pwmt.zathura.desktop" {
			t.Fatalf("expected zathura alias, got %q", got)
		}
		if got := cfg.ResolveAlias("default_apps", "firefox"); got != "firefox" {
			t.Fatalf("expected unmatched alias to pass through, got %q", got)
		}
	})
}

func TestDefaultDirsConfig(t *testing.T) {
	if !slices.Contains(config.KnownDomains(), "default-dirs") {
		t.Fatalf("expected KnownDomains() to include default-dirs, got %v", config.KnownDomains())
	}

	t.Run("env override", func(t *testing.T) {
		t.Setenv("CONF_BACKENDS_DEFAULT_DIRS", "xdg-user-dirs")
		cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if got := cfg.BackendOverride("default-dirs"); got != "xdg-user-dirs" {
			t.Fatalf("expected default-dirs=xdg-user-dirs from env, got %q", got)
		}
	})

	t.Run("toml hyphenated and underscored backend key", func(t *testing.T) {
		cfg, err := config.ParseString("[backends]\ndefault-dirs = \"user-dirs\"\n")
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfg.BackendOverride("default-dirs"); got != "user-dirs" {
			t.Fatalf("expected default-dirs=user-dirs, got %q", got)
		}

		cfgUnder, err := config.ParseString("[backends]\ndefault_dirs = \"xdg-user-dirs\"\n")
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfgUnder.BackendOverride("default-dirs"); got != "xdg-user-dirs" {
			t.Fatalf("expected default-dirs=xdg-user-dirs, got %q", got)
		}
	})

	t.Run("aliases default_dirs", func(t *testing.T) {
		src := `
[aliases.default_dirs]
dl = "download"
`
		cfg, err := config.ParseString(src)
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if got := cfg.ResolveAlias("default_dirs", "dl"); got != "download" {
			t.Fatalf("expected dl alias, got %q", got)
		}
	})
}

func TestBatteryConfig(t *testing.T) {
	if !slices.Contains(config.KnownDomains(), "battery") {
		t.Fatalf("expected KnownDomains() to include battery, got %v", config.KnownDomains())
	}
	t.Setenv("CONF_BACKENDS_BATTERY", "upower")
	t.Setenv("CONF_DEFAULTS_BATTERY", "BAT1")
	cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := cfg.BackendOverride("battery"); got != "upower" {
		t.Fatalf("expected battery=upower from env, got %q", got)
	}
	if got := cfg.GetDefault(config.DefaultBattery, ""); got != "BAT1" {
		t.Fatalf("expected battery default BAT1 from env, got %q", got)
	}
}

func TestPersonalizationConfig(t *testing.T) {
	known := config.KnownDomains()
	if !slices.Contains(known, "background") || !slices.Contains(known, "cursor") {
		t.Fatalf("expected KnownDomains() to include background and cursor, got %v", known)
	}

	t.Setenv("CONF_BACKENDS_BACKGROUND", "xwallpaper")
	t.Setenv("CONF_BACKENDS_CURSOR", "xcursor")
	t.Setenv("CONF_DEFAULTS_BACKGROUND_MODE", "fit")
	t.Setenv("CONF_DEFAULTS_CURSOR_SIZE", "32")

	cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := cfg.BackendOverride("background"); got != "xwallpaper" {
		t.Errorf("background override = %q, want xwallpaper", got)
	}
	if got := cfg.BackendOverride("cursor"); got != "xcursor" {
		t.Errorf("cursor override = %q, want xcursor", got)
	}
	if got := cfg.GetDefault(config.DefaultBackgroundMode, ""); got != "fit" {
		t.Errorf("background_mode default = %q, want fit", got)
	}
	if got := cfg.GetDefault(config.DefaultCursorSize, ""); got != "32" {
		t.Errorf("cursor_size default = %q, want 32", got)
	}

	parsed, err := config.ParseString(`
[aliases.backgrounds]
nord = "~/Pictures/nord.png"

[aliases.cursors]
bibata = "Bibata-Modern-Classic"
`)
	if err != nil {
		t.Fatalf("ParseString failed: %v", err)
	}
	if got := parsed.ResolveAlias(config.AliasBackgrounds, "nord"); got != "~/Pictures/nord.png" {
		t.Errorf("backgrounds alias = %q, want ~/Pictures/nord.png", got)
	}
	if got := parsed.ResolveAlias(config.AliasCursors, "bibata"); got != "Bibata-Modern-Classic" {
		t.Errorf("cursors alias = %q, want Bibata-Modern-Classic", got)
	}
}
func TestAuditConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		cfg := config.Default()
		if !cfg.Audit.Enabled {
			t.Errorf("expected Audit.Enabled default true")
		}
		if cfg.Audit.Path != "" {
			t.Errorf("expected Audit.Path default empty, got %q", cfg.Audit.Path)
		}
		if cfg.Audit.IncludeReads {
			t.Errorf("expected Audit.IncludeReads default false")
		}
		if cfg.Audit.MaxEntries != config.DefaultAuditMaxEntries {
			t.Errorf("Audit.MaxEntries = %d, want %d", cfg.Audit.MaxEntries, config.DefaultAuditMaxEntries)
		}
	})

	t.Run("toml parsing", func(t *testing.T) {
		src := `
[audit]
enabled = false
path = "/tmp/my-audit.jsonl"
include_reads = true
max_entries = 0
`
		cfg, err := config.ParseString(src)
		if err != nil {
			t.Fatalf("ParseString failed: %v", err)
		}
		if cfg.Audit.Enabled {
			t.Errorf("expected Audit.Enabled=false")
		}
		if cfg.Audit.Path != "/tmp/my-audit.jsonl" {
			t.Errorf("Audit.Path = %q, want /tmp/my-audit.jsonl", cfg.Audit.Path)
		}
		if !cfg.Audit.IncludeReads {
			t.Errorf("expected Audit.IncludeReads=true")
		}
		if cfg.Audit.MaxEntries != 0 {
			t.Errorf("Audit.MaxEntries = %d, want 0", cfg.Audit.MaxEntries)
		}
	})

	t.Run("env overrides", func(t *testing.T) {
		t.Setenv("CONF_AUDIT_ENABLED", "false")
		t.Setenv("CONF_AUDIT_PATH", "/var/tmp/conf-audit.jsonl")
		t.Setenv("CONF_AUDIT_INCLUDE_READS", "true")
		t.Setenv("CONF_AUDIT_MAX_ENTRIES", "250")

		cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.Audit.Enabled {
			t.Errorf("expected Audit.Enabled=false from env")
		}
		if cfg.Audit.Path != "/var/tmp/conf-audit.jsonl" {
			t.Errorf("Audit.Path = %q, want /var/tmp/conf-audit.jsonl", cfg.Audit.Path)
		}
		if !cfg.Audit.IncludeReads {
			t.Errorf("expected Audit.IncludeReads=true from env")
		}
		if cfg.Audit.MaxEntries != 250 {
			t.Errorf("Audit.MaxEntries = %d, want 250", cfg.Audit.MaxEntries)
		}
	})

	t.Run("ApplyAuditEnv", func(t *testing.T) {
		base := config.DefaultAuditConfig()
		t.Setenv("CONF_AUDIT_ENABLED", "false")
		t.Setenv("CONF_AUDIT_PATH", "~/custom-audit.jsonl")
		t.Setenv("CONF_AUDIT_INCLUDE_READS", "true")
		t.Setenv("CONF_AUDIT_MAX_ENTRIES", "42")

		got := config.ApplyAuditEnv(base)
		if got.Enabled {
			t.Errorf("expected Enabled=false")
		}
		if got.Path != "~/custom-audit.jsonl" {
			t.Errorf("Path = %q, want ~/custom-audit.jsonl", got.Path)
		}
		if !got.IncludeReads {
			t.Errorf("expected IncludeReads=true")
		}
		if got.MaxEntries != 42 {
			t.Errorf("MaxEntries = %d, want 42", got.MaxEntries)
		}
	})
}

func TestWifiConfig(t *testing.T) {
	if !slices.Contains(config.KnownDomains(), "wifi") {
		t.Fatalf("expected KnownDomains() to include wifi, got %v", config.KnownDomains())
	}
	t.Setenv("CONF_BACKENDS_WIFI", "iwd")
	cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := cfg.BackendOverride("wifi"); got != "iwd" {
		t.Fatalf("expected wifi=iwd from env, got %q", got)
	}
}
