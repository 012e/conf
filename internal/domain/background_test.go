package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestParseBackgroundMode(t *testing.T) {
	valid := map[string]BackgroundMode{
		"fill":      BackgroundModeFill,
		"FILL":      BackgroundModeFill,
		" fit ":     BackgroundModeFit,
		"stretch":   BackgroundModeStretch,
		"center":    BackgroundModeCenter,
		"tile":      BackgroundModeTile,
		"span":      BackgroundModeSpan,
	}
	for input, want := range valid {
		got, err := ParseBackgroundMode(input)
		if err != nil {
			t.Errorf("ParseBackgroundMode(%q) unexpected error: %v", input, err)
		}
		if got != want {
			t.Errorf("ParseBackgroundMode(%q) = %q, want %q", input, got, want)
		}
	}

	for _, bad := range []string{"", "zoom", "crop", "auto"} {
		_, err := ParseBackgroundMode(bad)
		if err == nil {
			t.Errorf("ParseBackgroundMode(%q) expected error, got nil", bad)
		} else if !strings.HasPrefix(err.Error(), "invalid argument: ") {
			t.Errorf("ParseBackgroundMode(%q) error %q missing usage prefix", bad, err.Error())
		}
	}

	modes := ValidBackgroundModes()
	if !slices.Equal(modes, []BackgroundMode{
		BackgroundModeFill,
		BackgroundModeFit,
		BackgroundModeStretch,
		BackgroundModeCenter,
		BackgroundModeTile,
		BackgroundModeSpan,
	}) {
		t.Errorf("unexpected ValidBackgroundModes: %v", modes)
	}
}

func TestNormalizeHexColor(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"#1e1e2e", "#1e1e2e"},
		{"#1E1E2E", "#1e1e2e"},
		{"1e1e2e", "#1e1e2e"},
		{"#fff", "#ffffff"},
		{"#AbC", "#aabbcc"},
		{"0f8", "#00ff88"},
		{"  #000  ", "#000000"},
	}
	for _, tc := range cases {
		got, err := NormalizeHexColor(tc.in)
		if err != nil {
			t.Errorf("NormalizeHexColor(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("NormalizeHexColor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{"", "#", "#12", "#1234", "#1234567", "#gggggg", "red"} {
		_, err := NormalizeHexColor(bad)
		if err == nil {
			t.Errorf("NormalizeHexColor(%q) expected error, got nil", bad)
		} else if !strings.HasPrefix(err.Error(), "invalid argument: ") {
			t.Errorf("NormalizeHexColor(%q) error %q missing usage prefix", bad, err.Error())
		}
	}
}
