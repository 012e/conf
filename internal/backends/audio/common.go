package audio

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/domain"
)

// VolumeSpec represents a parsed absolute or relative volume change in percent (0..150).
type VolumeSpec struct {
	Percent  int
	Relative bool
}

// ParseVolumeSpec parses specs like "50", "50%", "+5%", "-10%", "+5", "-5", or "0.5".
// Integers are interpreted as percent; absolute decimals without "%" in 0.0-1.5 are
// interpreted as ratios (e.g. "0.5" -> 50%, "1.5" -> 150%). Ambiguous decimals without "%"
// above 1.5 or with a relative sign return an error.
func ParseVolumeSpec(spec string) (VolumeSpec, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return VolumeSpec{}, fmt.Errorf("empty volume value")
	}

	relative := false
	sign := 1
	if strings.HasPrefix(s, "+") {
		relative = true
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		relative = true
		sign = -1
		s = s[1:]
	}

	isPercent := strings.HasSuffix(s, "%")
	if isPercent {
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return VolumeSpec{}, fmt.Errorf("invalid volume %q", spec)
	}
	if val < 0 {
		return VolumeSpec{}, fmt.Errorf("invalid volume %q: must be non-negative", spec)
	}

	var pct int
	if !isPercent && strings.Contains(s, ".") {
		if relative {
			prefix := "+"
			if sign < 0 {
				prefix = "-"
			}
			return VolumeSpec{}, fmt.Errorf("ambiguous relative decimal volume %q (use %s%s%% for percent)", spec, prefix, s)
		}
		if val > 1.5 {
			return VolumeSpec{}, fmt.Errorf("ambiguous decimal volume %q (use %s%% for percent or 0.0-1.5 for ratio)", spec, s)
		}
		pct = int(val*100 + 0.5)
	} else {
		pct = int(val + 0.5)
	}

	if relative {
		return VolumeSpec{Percent: sign * pct, Relative: true}, nil
	}
	if pct > 150 {
		return VolumeSpec{}, fmt.Errorf("volume %d%% exceeds max 150%%", pct)
	}
	return VolumeSpec{Percent: pct}, nil
}

// MatchDevice resolves a device by exact ID, exact Name, or case-insensitive substring of Name/Description.
func MatchDevice(devices []domain.AudioDevice, query string) (domain.AudioDevice, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return domain.AudioDevice{}, fmt.Errorf("empty device query")
	}
	if len(devices) == 0 {
		return domain.AudioDevice{}, fmt.Errorf("no audio devices available")
	}

	for _, d := range devices {
		if d.ID != "" && d.ID == q {
			return d, nil
		}
		if d.Name == q {
			return d, nil
		}
	}

	ql := strings.ToLower(q)
	var matches []domain.AudioDevice
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), ql) || strings.Contains(strings.ToLower(d.Description), ql) {
			matches = append(matches, d)
		}
	}

	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		var names []string
		for _, m := range matches {
			names = append(names, fmt.Sprintf("%s (%s)", m.Description, m.Name))
		}
		return domain.AudioDevice{}, fmt.Errorf("ambiguous audio device %q; matches: %s", q, strings.Join(names, ", "))
	}

	var avail []string
	for _, d := range devices {
		avail = append(avail, fmt.Sprintf("%s (%s)", d.Description, d.Name))
	}
	return domain.AudioDevice{}, fmt.Errorf("audio device %q not found; available: %s", q, strings.Join(avail, ", "))
}

// NormalizeMuteMode normalizes mute mode input to "0", "1", or "toggle".
func NormalizeMuteMode(mode string) (string, error) {
	parsed, err := domain.ParseSwitchModeWith(mode, "mute", []string{"mute", "muted"}, []string{"unmute", "unmuted"})
	if err != nil {
		return "", err
	}
	switch parsed {
	case domain.SwitchOn:
		return "1", nil
	case domain.SwitchOff:
		return "0", nil
	default:
		return "toggle", nil
	}
}
