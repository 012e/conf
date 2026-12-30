package domain_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestParseVolume(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in        string
		want      int
		fail      bool
		errSubstr string
	}{
		{"0", 0, false, ""},
		{"0%", 0, false, ""},
		{"50", 50, false, ""},
		{"50%", 50, false, ""},
		{"50.5%", 51, false, ""},
		{"0.5", 50, false, ""},
		{"1.0", 100, false, ""},
		{"1.5", 150, false, ""},
		{"1", 1, false, ""},
		{"", 0, true, "empty volume value"},
		{"+5%", 0, true, "relative adjustments are not supported"},
		{"-5%", 0, true, "relative adjustments are not supported"},
		{"+5", 0, true, "relative adjustments are not supported"},
		{"-5", 0, true, "relative adjustments are not supported"},
		{"1.6", 0, true, "ambiguous decimal volume"},
		{"50.5", 0, true, "ambiguous decimal volume"},
		{"200%", 0, true, "exceeds max 150%"},
		{"abc", 0, true, "invalid volume"},
		{"NaN", 0, true, "invalid volume"},
		{"Inf", 0, true, "invalid volume"},
	}

	for _, tc := range cases {
		got, err := domain.ParseVolume(tc.in)
		if tc.fail {
			if err == nil {
				t.Errorf("ParseVolume(%q) expected error, got %d", tc.in, got)
				continue
			}
			if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("ParseVolume(%q) error = %q, want substring %q", tc.in, err.Error(), tc.errSubstr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVolume(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseVolume(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseVolumeStep(t *testing.T) {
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
		{"150%", 150, false, ""},
		{"", 0, true, "empty volume step"},
		{"+5%", 0, true, "unsigned percentage"},
		{"-5%", 0, true, "unsigned percentage"},
		{"0.5", 0, true, "ambiguous decimal volume step"},
		{"0", 0, true, "greater than 0"},
		{"0%", 0, true, "greater than 0"},
		{"0.4%", 0, true, "greater than 0"},
		{"200%", 0, true, "exceeds max 150%"},
		{"abc", 0, true, "invalid volume step"},
		{"NaN", 0, true, "invalid volume step"},
		{"Inf", 0, true, "invalid volume step"},
	}

	for _, tc := range cases {
		got, err := domain.ParseVolumeStep(tc.in)
		if tc.fail {
			if err == nil {
				t.Errorf("ParseVolumeStep(%q) expected error, got %d", tc.in, got)
				continue
			}
			if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("ParseVolumeStep(%q) error = %q, want substring %q", tc.in, err.Error(), tc.errSubstr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVolumeStep(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseVolumeStep(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
