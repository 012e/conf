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
	if _, err := config.ParseString(`[backends\naudio = `); err == nil {
		t.Fatalf("expected error for invalid TOML")
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("CONF_BACKENDS_AUDIO", "pactl")
	t.Setenv("CONF_DEFAULTS_TOUCHPAD", "ELAN")
	cfg, err := config.Load(t.TempDir() + "/missing.toml")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.BackendOverride("audio") != "pactl" {
		t.Fatalf("expected audio override pactl from env, got %q", cfg.BackendOverride("audio"))
	}
	if cfg.GetDefault("touchpad", "") != "ELAN" {
		t.Fatalf("expected touchpad default ELAN from env, got %q", cfg.GetDefault("touchpad", ""))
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
	t.Setenv("CONF_BACKENDS_POINTER", "xinput")
	t.Setenv("CONF_BACKENDS_KEYBOARD", "kbdctl")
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
	if got := cfg.BackendOverride("pointer"); got != "xinput" {
		t.Fatalf("expected pointer override xinput, got %q", got)
	}
	if got := cfg.BackendOverride("keyboard"); got != "kbdctl" {
		t.Fatalf("expected keyboard override kbdctl, got %q", got)
	}
	if got := cfg.BackendOverride("bluetooth"); got != "bluetoothctl" {
		t.Fatalf("expected bluetooth override bluetoothctl, got %q", got)
	}
}

func TestMixedCaseKeyLookup(t *testing.T) {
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
	t.Setenv("CONF_DEFAULTS_TOUCHPAD", "ELAN")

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
	if got := cfg.GetDefault("touchpad", ""); got != "ELAN" {
		t.Fatalf("expected built-in touchpad default ELAN, got %q", got)
	}
}

func TestLoadWithOptionsRequireFile(t *testing.T) {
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
