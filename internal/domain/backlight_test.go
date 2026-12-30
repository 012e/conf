package domain_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestParseBrightness(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in        string
		want      int
		fail      bool
		errSubstr string
	}{
		{"1", 1, false, ""},
		{"1%", 1, false, ""},
		{"50", 50, false, ""},
		{"50%", 50, false, ""},
		{"50.5%", 51, false, ""},
		{"0.5", 50, false, ""},
		{"1.0", 100, false, ""},
		{"0.01", 1, false, ""},
		{"100", 100, false, ""},
		{"100%", 100, false, ""},
		{"0.5%", 1, false, ""},
		{"", 0, true, "empty brightness value"},
		{"+5%", 0, true, "relative adjustments are not supported"},
		{"-5%", 0, true, "relative adjustments are not supported"},
		{"+5", 0, true, "relative adjustments are not supported"},
		{"-5", 0, true, "relative adjustments are not supported"},
		{"0", 0, true, "below min 1%"},
		{"0%", 0, true, "below min 1%"},
		{"0.0", 0, true, "below min 1%"},
		{"0.4%", 0, true, "below min 1%"},
		{"1.5", 0, true, "ambiguous decimal brightness"},
		{"50.5", 0, true, "ambiguous decimal brightness"},
		{"101%", 0, true, "exceeds max 100%"},
		{"200%", 0, true, "exceeds max 100%"},
		{"abc", 0, true, "invalid brightness"},
		{"NaN", 0, true, "invalid brightness"},
		{"Inf", 0, true, "invalid brightness"},
	}

	for _, tc := range cases {
		got, err := domain.ParseBrightness(tc.in)
		if tc.fail {
			if err == nil {
				t.Errorf("ParseBrightness(%q) expected error, got %d", tc.in, got)
				continue
			}
			if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("ParseBrightness(%q) error = %q, want substring %q", tc.in, err.Error(), tc.errSubstr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseBrightness(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseBrightness(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseBrightnessStep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in        string
		want      int
		fail      bool
		errSubstr string
	}{
		{"5", 5, false, ""},
		{"5%", 5, false, ""},
		{"10%", 10, false, ""},
		{"0.5%", 1, false, ""},
		{"100%", 100, false, ""},
		{"", 0, true, "empty brightness step"},
		{"+5%", 0, true, "unsigned percentage"},
		{"-5%", 0, true, "unsigned percentage"},
		{"0.5", 0, true, "ambiguous decimal brightness step"},
		{"0", 0, true, "greater than 0"},
		{"0%", 0, true, "greater than 0"},
		{"0.4%", 0, true, "greater than 0"},
		{"101%", 0, true, "exceeds max 100%"},
		{"200%", 0, true, "exceeds max 100%"},
		{"abc", 0, true, "invalid brightness step"},
		{"NaN", 0, true, "invalid brightness step"},
		{"Inf", 0, true, "invalid brightness step"},
	}

	for _, tc := range cases {
		got, err := domain.ParseBrightnessStep(tc.in)
		if tc.fail {
			if err == nil {
				t.Errorf("ParseBrightnessStep(%q) expected error, got %d", tc.in, got)
				continue
			}
			if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("ParseBrightnessStep(%q) error = %q, want substring %q", tc.in, err.Error(), tc.errSubstr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseBrightnessStep(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseBrightnessStep(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
