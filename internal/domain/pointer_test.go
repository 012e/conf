package domain_test

import (
	"testing"

	"conf/internal/domain"
)

func TestParsePointerSpeed(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in   string
		want int
	}{
		{"0", 0},
		{"0%", 0},
		{"50", 50},
		{"50%", 50},
		{"100", 100},
		{"100%", 100},
		{"0.0", 0},
		{"0.5", 50},
		{"0.75", 75},
		{"1.0", 100},
		{"50.6%", 51},
		{" 60% ", 60},
	}
	for _, tc := range valid {
		got, err := domain.ParsePointerSpeed(tc.in)
		if err != nil {
			t.Errorf("ParsePointerSpeed(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParsePointerSpeed(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"+10%",
		"-10%",
		"-5",
		"101",
		"101%",
		"1.5",
		"abc",
		"NaN",
		"Inf",
	}
	for _, in := range invalid {
		if _, err := domain.ParsePointerSpeed(in); err == nil {
			t.Errorf("ParsePointerSpeed(%q) expected error, got nil", in)
		}
	}
}

func TestParsePointerSpeedStep(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in   string
		want int
	}{
		{"1", 1},
		{"10", 10},
		{"10%", 10},
		{"100%", 100},
		{"5.6%", 6},
	}
	for _, tc := range valid {
		got, err := domain.ParsePointerSpeedStep(tc.in)
		if err != nil {
			t.Errorf("ParsePointerSpeedStep(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParsePointerSpeedStep(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"0",
		"0%",
		"-5",
		"+5%",
		"0.5",
		"101%",
		"abc",
	}
	for _, in := range invalid {
		if _, err := domain.ParsePointerSpeedStep(in); err == nil {
			t.Errorf("ParsePointerSpeedStep(%q) expected error, got nil", in)
		}
	}
}

func TestClampPointerSpeed(t *testing.T) {
	t.Parallel()
	if got := domain.ClampPointerSpeed(-5); got != 0 {
		t.Errorf("ClampPointerSpeed(-5) = %d, want 0", got)
	}
	if got := domain.ClampPointerSpeed(50); got != 50 {
		t.Errorf("ClampPointerSpeed(50) = %d, want 50", got)
	}
	if got := domain.ClampPointerSpeed(150); got != 100 {
		t.Errorf("ClampPointerSpeed(150) = %d, want 100", got)
	}
}
