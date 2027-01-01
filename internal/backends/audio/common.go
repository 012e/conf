package audio

import (
	"fmt"
	"strings"

	"conf/internal/domain"
)

func validateVolumePercent(percent int) error {
	if percent < 0 {
		return fmt.Errorf("invalid volume %d%%: must be non-negative", percent)
	}
	if percent > domain.MaxVolumePercent {
		return fmt.Errorf("volume %d%% exceeds max %d%%", percent, domain.MaxVolumePercent)
	}
	return nil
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

const muteModeToggle = "toggle"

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
		return muteModeToggle, nil
	}
}
