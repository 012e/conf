package domain_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestValidateSleepTimeouts(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name                   string
		standby, suspend, off int
	}{
		{"all zero", 0, 0, 0},
		{"off only", 0, 0, 600},
		{"standby and off", 300, 0, 600},
		{"standby and suspend", 300, 600, 0},
		{"all equal", 300, 300, 300},
		{"strictly increasing", 300, 600, 900},
		{"standby only", 300, 0, 0},
		{"suspend only", 0, 300, 0},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := domain.ValidateSleepTimeouts(tc.standby, tc.suspend, tc.off); err != nil {
				t.Fatalf("ValidateSleepTimeouts(%d, %d, %d) unexpected error: %v", tc.standby, tc.suspend, tc.off, err)
			}
		})
	}

	invalid := []struct {
		name                   string
		standby, suspend, off int
		wantSubstrs            []string
	}{
		{
			name:        "negative standby",
			standby:     -1,
			wantSubstrs: []string{"standby", "-1"},
		},
		{
			name:        "negative suspend",
			suspend:     -5,
			wantSubstrs: []string{"suspend", "-5"},
		},
		{
			name:        "negative off",
			off:         -10,
			wantSubstrs: []string{"off", "-10"},
		},
		{
			name:        "standby greater than suspend",
			standby:     600,
			suspend:     300,
			off:         900,
			wantSubstrs: []string{"10m", "5m", "--standby", "--suspend"},
		},
		{
			name:        "suspend greater than off",
			standby:     300,
			suspend:     900,
			off:         600,
			wantSubstrs: []string{"15m", "10m", "--suspend"},
		},
		{
			name:        "standby greater than off with suspend disabled",
			standby:     90,
			suspend:     0,
			off:         60,
			wantSubstrs: []string{"1m30s", "1m", "--standby"},
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := domain.ValidateSleepTimeouts(tc.standby, tc.suspend, tc.off)
			if err == nil {
				t.Fatalf("ValidateSleepTimeouts(%d, %d, %d) expected error, got nil", tc.standby, tc.suspend, tc.off)
			}
			msg := err.Error()
			if !strings.HasPrefix(msg, "invalid argument:") {
				t.Fatalf("expected error to start with %q, got %q", "invalid argument:", msg)
			}
			for _, sub := range tc.wantSubstrs {
				if !strings.Contains(msg, sub) {
					t.Errorf("expected error %q to contain %q", msg, sub)
				}
			}
		})
	}
}
