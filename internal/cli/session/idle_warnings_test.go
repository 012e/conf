package session_test

import (
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestIdleWarnings(t *testing.T) {
	t.Parallel()
	timer := &fakeTimer{state: domain.IdleTimeouts{ACSec: 60, BatterySec: 60, Warnings: []string{"shared caveat"}}}

	_, stderr, err := runIdle(t, timer, timer, false, "get")
	if err != nil || strings.Count(stderr, "shared caveat") != 1 {
		t.Fatalf("overview must print each warning once: %q, %v", stderr, err)
	}
	_, stderr, err = runIdle(t, timer, timer, false, "sleep", "get")
	if err != nil || !strings.Contains(stderr, "shared caveat") {
		t.Fatalf("single action: %q, %v", stderr, err)
	}
	out, stderr, err := runIdle(t, timer, timer, true, "sleep", "get")
	if err != nil || stderr != "" || !strings.Contains(out, `"warnings"`) {
		t.Fatalf("JSON: %q %q, %v", out, stderr, err)
	}
}
