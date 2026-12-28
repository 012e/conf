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

func formatSleepSummary(st domain.SessionState, p term.Palette) string {
	if !st.Enabled {
		return p.Warn("off")
	}
	var parts []string
	if st.StandbySec > 0 {
		parts = append(parts, "standby "+formatDurationSec(st.StandbySec))
	}
	if st.SuspendSec > 0 {
		parts = append(parts, "suspend "+formatDurationSec(st.SuspendSec))
	}
	if st.OffSec > 0 {
		parts = append(parts, "off "+formatDurationSec(st.OffSec))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s (no timeouts)", p.OK("on"))
	}
	return fmt.Sprintf("%s (%s)", p.OK("on"), strings.Join(parts, ", "))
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
