package domain_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestIdleTimeoutUpdateSingle(t *testing.T) {
	t.Parallel()
	sec := func(v int) *int { return &v }
	for _, tc := range []struct {
		name    string
		update  domain.IdleTimeoutUpdate
		want    int
		wantErr string
	}{
		{name: "same", update: domain.IdleTimeoutUpdate{ACSec: sec(600), BatterySec: sec(600)}, want: 600},
		{name: "never", update: domain.IdleTimeoutUpdate{ACSec: sec(0), BatterySec: sec(0)}},
		{name: "empty", wantErr: "no idle timeout"},
		{name: "negative", update: domain.IdleTimeoutUpdate{ACSec: sec(-1), BatterySec: sec(-1)}, wantErr: "non-negative"},
		{name: "ac only", update: domain.IdleTimeoutUpdate{ACSec: sec(600)}, wantErr: "same timeout on AC and battery"},
		{name: "battery only", update: domain.IdleTimeoutUpdate{BatterySec: sec(600)}, wantErr: "same timeout on AC and battery"},
		{name: "different", update: domain.IdleTimeoutUpdate{ACSec: sec(600), BatterySec: sec(300)}, wantErr: "same timeout on AC and battery"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.update.Single("tool")
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want invalid argument containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Single() = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}
