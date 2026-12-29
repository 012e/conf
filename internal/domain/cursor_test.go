package domain

import (
	"strings"
	"testing"
)

func TestValidateCursorSize(t *testing.T) {
	t.Parallel()
	for _, ok := range []int{1, 16, 24, 32, 48, 512} {
		if err := ValidateCursorSize(ok); err != nil {
			t.Errorf("ValidateCursorSize(%d) unexpected error: %v", ok, err)
		}
	}
	for _, bad := range []int{-24, -1, 0, 513, 1024} {
		err := ValidateCursorSize(bad)
		if err == nil {
			t.Errorf("ValidateCursorSize(%d) expected error, got nil", bad)
		} else if !strings.HasPrefix(err.Error(), "invalid argument: ") {
			t.Errorf("ValidateCursorSize(%d) error %q missing usage prefix", bad, err.Error())
		}
	}
}
