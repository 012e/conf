package domain_test

import (
	"testing"

	"conf/internal/domain"
)

func TestNormalizeBatteryState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw  string
		want domain.BatteryState
	}{
		{"charging", domain.BatteryCharging},
		{" Charging ", domain.BatteryCharging},
		{"CHARGING", domain.BatteryCharging},
		{"discharging", domain.BatteryDischarging},
		{"Discharging", domain.BatteryDischarging},
		{"pending-discharge", domain.BatteryDischarging},
		{"empty", domain.BatteryDischarging},
		{"full", domain.BatteryFull},
		{"Full", domain.BatteryFull},
		{"fully-charged", domain.BatteryFull},
		{"not charging", domain.BatteryNotCharging},
		{"Not charging", domain.BatteryNotCharging},
		{"not-charging", domain.BatteryNotCharging},
		{"pending-charge", domain.BatteryNotCharging},
		{"", domain.BatteryUnknown},
		{"unknown", domain.BatteryUnknown},
		{"something-else", domain.BatteryUnknown},
	}

	for _, tc := range tests {
		if got := domain.NormalizeBatteryState(tc.raw); got != tc.want {
			t.Errorf("NormalizeBatteryState(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
