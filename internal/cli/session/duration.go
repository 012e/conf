package session

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"conf/internal/domain"
	"conf/internal/term"
)

// parseTimeoutSec parses a duration string into whole non-negative seconds.
// "off" and "never" (case-insensitive) disable the timeout (0 seconds).
// Bare integers are treated as seconds (e.g. "300", "0"); Go duration strings
// such as "5m", "10m30s", and "1h" are also accepted.
func parseTimeoutSec(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("invalid argument %q: timeout cannot be empty", raw)
	}
	if strings.EqualFold(s, "off") || strings.EqualFold(s, "never") {
		return 0, nil
	}
	if secs, err := strconv.Atoi(s); err == nil {
		if secs < 0 {
			return 0, fmt.Errorf("invalid argument %q: timeout must be non-negative", raw)
		}
		return secs, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid argument %q: expected seconds, duration (e.g. 300, 5m, 1h), or off/never", raw)
	}
	if d < 0 {
		return 0, fmt.Errorf("invalid argument %q: timeout must be non-negative", raw)
	}
	if d%time.Second != 0 {
		return 0, fmt.Errorf("invalid argument %q: timeout must be a whole number of seconds", raw)
	}
	return int(d / time.Second), nil
}

// formatDurationSec renders a non-negative duration in seconds cleanly (e.g. 600 -> "10m", 90 -> "1m30s").
func formatDurationSec(sec int) string {
	if sec <= 0 {
		return "0s"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	var b strings.Builder
	if h > 0 {
		fmt.Fprintf(&b, "%dh", h)
	}
	if m > 0 {
		fmt.Fprintf(&b, "%dm", m)
	}
	if s > 0 {
		fmt.Fprintf(&b, "%ds", s)
	}
	return b.String()
}

// formatIdleTimeouts renders idle timeouts, splitting them by power source only when they differ.
func formatIdleTimeouts(t domain.IdleTimeouts, p term.Palette) string {
	format := func(sec int) string {
		if sec <= 0 {
			return p.Warn("never")
		}
		return p.OK(formatDurationSec(sec))
	}
	if t.ACSec == t.BatterySec {
		return format(t.ACSec)
	}
	return fmt.Sprintf("%s plugged in, %s on battery", format(t.ACSec), format(t.BatterySec))
}

func formatScreenSaverSummary(st domain.SessionState, p term.Palette) string {
	if !st.ScreenSaver {
		return p.Warn("off")
	}
	if st.ScreenSaverSec > 0 {
		return fmt.Sprintf("%s (after %s)", p.OK("on"), formatDurationSec(st.ScreenSaverSec))
	}
	return p.OK("on")
}
