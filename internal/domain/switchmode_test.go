package domain_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestParseSwitchMode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw     string
		label   string
		want    domain.SwitchMode
		wantErr string
	}{
		{"", "dpms", domain.SwitchToggle, ""},
		{"   ", "dpms", domain.SwitchToggle, ""},
		{"toggle", "dpms", domain.SwitchToggle, ""},
		{"TOGGLE", "dpms", domain.SwitchToggle, ""},
		{"on", "dpms", domain.SwitchOn, ""},
		{" ON ", "dpms", domain.SwitchOn, ""},
		{"enable", "dpms", domain.SwitchOn, ""},
		{"enabled", "dpms", domain.SwitchOn, ""},
		{"true", "dpms", domain.SwitchOn, ""},
		{"1", "dpms", domain.SwitchOn, ""},
		{"off", "dpms", domain.SwitchOff, ""},
		{"disable", "dpms", domain.SwitchOff, ""},
		{"disabled", "dpms", domain.SwitchOff, ""},
		{"false", "dpms", domain.SwitchOff, ""},
		{"0", "dpms", domain.SwitchOff, ""},
		{"invalid", "bluetooth power", "", `invalid bluetooth power mode "invalid" (expected on, off, or toggle)`},
		{"bad", "", "", `invalid switch mode "bad" (expected on, off, or toggle)`},
	}

	for _, tc := range cases {
		t.Run(tc.label+"_"+tc.raw, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ParseSwitchMode(tc.raw, tc.label)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("ParseSwitchMode(%q, %q) expected error %q, got nil", tc.raw, tc.label, tc.wantErr)
				}
				if err.Error() != tc.wantErr {
					t.Fatalf("ParseSwitchMode(%q, %q) error = %q, want %q", tc.raw, tc.label, err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseSwitchMode(%q, %q) unexpected error: %v", tc.raw, tc.label, err)
			}
			if got != tc.want {
				t.Fatalf("ParseSwitchMode(%q, %q) = %q, want %q", tc.raw, tc.label, got, tc.want)
			}
		})
	}
}

func TestParseSwitchModeWith(t *testing.T) {
	t.Parallel()
	onAliases := []string{"mute", "muted"}
	offAliases := []string{"unmute", "unmuted"}

	cases := []struct {
		raw     string
		want    domain.SwitchMode
		wantErr bool
	}{
		{"mute", domain.SwitchOn, false},
		{" MUTED ", domain.SwitchOn, false},
		{"unmute", domain.SwitchOff, false},
		{"Unmuted", domain.SwitchOff, false},
		{"on", domain.SwitchOn, false},
		{"off", domain.SwitchOff, false},
		{"toggle", domain.SwitchToggle, false},
		{"", domain.SwitchToggle, false},
		{"pause", "", true},
	}

	for _, tc := range cases {
		got, err := domain.ParseSwitchModeWith(tc.raw, "mute", onAliases, offAliases)
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "invalid mute mode") {
				t.Fatalf("ParseSwitchModeWith(%q) expected invalid mute mode error, got %v", tc.raw, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseSwitchModeWith(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParseSwitchModeWith(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
