package config_test

import (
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

[aliases.audio_sinks]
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
	if got := cfg.ResolveAlias("audio_sinks", "headset"); got != "alsa_output.usb-Plantronics#1" {
		t.Fatalf("unexpected alias (hash inside quotes should not strip): %q", got)
	}
	if got := cfg.ResolveAlias("audio_sinks", "unknown"); got != "unknown" {
		t.Fatalf("expected unmatched alias to pass through, got %q", got)
	}
}

func TestParseRejectsOutsideSection(t *testing.T) {
	if _, err := config.ParseString(`audio = "wpctl"`); err == nil {
		t.Fatalf("expected error for key outside section")
	}
}
