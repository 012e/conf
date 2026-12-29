package domain_test

import (
	"testing"

	"conf/internal/domain"
)

func TestParseCapsLockMode(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in   string
		want domain.CapsLockMode
	}{
		{"default", domain.CapsLockDefault},
		{"normal", domain.CapsLockDefault},
		{"DEFAULT", domain.CapsLockDefault},
		{"escape", domain.CapsLockEscape},
		{"esc", domain.CapsLockEscape},
		{"swap-escape", domain.CapsLockSwapEscape},
		{"swap-esc", domain.CapsLockSwapEscape},
		{"ctrl", domain.CapsLockCtrl},
		{"control", domain.CapsLockCtrl},
		{"swap-ctrl", domain.CapsLockSwapCtrl},
		{"swap-control", domain.CapsLockSwapCtrl},
		{"disabled", domain.CapsLockDisabled},
		{"off", domain.CapsLockDisabled},
		{"none", domain.CapsLockDisabled},
		{"  Esc ", domain.CapsLockEscape},
	}
	for _, tc := range valid {
		got, err := domain.ParseCapsLockMode(tc.in)
		if err != nil {
			t.Errorf("ParseCapsLockMode(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseCapsLockMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if _, err := domain.ParseCapsLockMode("bogus"); err == nil {
		t.Errorf("ParseCapsLockMode(bogus) expected error, got nil")
	}
}

func TestParseRepeatDelayAndRate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"200", 200},
		{"200ms", 200},
		{"200MS", 200},
		{" 150 ms ", 150},
	} {
		got, err := domain.ParseRepeatDelayMs(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseRepeatDelayMs(%q) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "0", "-10", "abc", "0ms"} {
		if _, err := domain.ParseRepeatDelayMs(bad); err == nil {
			t.Errorf("ParseRepeatDelayMs(%q) expected error, got nil", bad)
		}
	}

	for _, tc := range []struct {
		in   string
		want int
	}{
		{"30", 30},
		{"30Hz", 30},
		{"30hz", 30},
		{" 45 Hz ", 45},
	} {
		got, err := domain.ParseRepeatRateHz(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseRepeatRateHz(%q) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "0", "-5", "xyz", "0Hz"} {
		if _, err := domain.ParseRepeatRateHz(bad); err == nil {
			t.Errorf("ParseRepeatRateHz(%q) expected error, got nil", bad)
		}
	}
}
