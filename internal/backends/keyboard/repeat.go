package keyboard

import (
	"fmt"
	"regexp"
	"strconv"

	"conf/internal/domain"
)

var (
	reAutoRepeatEnabled = regexp.MustCompile(`(?m)^\s*auto repeat:\s*(on|off)\b`)
	reAutoRepeatRate    = regexp.MustCompile(`(?m)^\s*auto repeat delay:\s*(\d+)\s+repeat rate:\s*(\d+)\b`)
)

// ParseXsetRepeat extracts auto-repeat state, delay (ms), and rate (Hz) from `xset q`.
func ParseXsetRepeat(out string) (domain.KeyboardRepeatState, error) {
	var st domain.KeyboardRepeatState
	if m := reAutoRepeatEnabled.FindStringSubmatch(out); m != nil {
		st.Enabled = m[1] == "on"
	}
	m := reAutoRepeatRate.FindStringSubmatch(out)
	if m == nil {
		return domain.KeyboardRepeatState{}, fmt.Errorf("auto repeat delay/rate not found in xset q output")
	}
	st.DelayMs, _ = strconv.Atoi(m[1])
	st.RateHz, _ = strconv.Atoi(m[2])
	return st, nil
}

func (b *setxkbmapBackend) GetKeyboardRepeat() (domain.KeyboardRepeatState, error) {
	out, err := b.r.Run("xset", "q")
	if err != nil {
		return domain.KeyboardRepeatState{}, err
	}
	st, err := ParseXsetRepeat(out)
	if err != nil {
		return domain.KeyboardRepeatState{}, err
	}
	st.Backend = "xset"
	return st, nil
}

func (b *setxkbmapBackend) SetKeyboardRepeat(delayMs, rateHz int) (domain.KeyboardRepeatState, error) {
	if delayMs <= 0 {
		return domain.KeyboardRepeatState{}, fmt.Errorf("repeat delay must be a positive integer (ms), got %d", delayMs)
	}
	if rateHz <= 0 {
		return domain.KeyboardRepeatState{}, fmt.Errorf("repeat rate must be a positive integer (Hz), got %d", rateHz)
	}
	if _, err := b.r.Run("xset", "r", "rate", strconv.Itoa(delayMs), strconv.Itoa(rateHz)); err != nil {
		return domain.KeyboardRepeatState{}, err
	}
	return b.GetKeyboardRepeat()
}

func (b *setxkbmapBackend) SetKeyboardRepeatEnabled(mode domain.SwitchMode) (domain.KeyboardRepeatState, error) {
	var arg string
	switch mode {
	case domain.SwitchOn:
		arg = "on"
	case domain.SwitchOff:
		arg = "off"
	case domain.SwitchToggle:
		cur, err := b.GetKeyboardRepeat()
		if err != nil {
			return domain.KeyboardRepeatState{}, err
		}
		if cur.Enabled {
			arg = "off"
		} else {
			arg = "on"
		}
	default:
		return domain.KeyboardRepeatState{}, fmt.Errorf("invalid repeat mode %q", mode)
	}
	if _, err := b.r.Run("xset", "r", arg); err != nil {
		return domain.KeyboardRepeatState{}, err
	}
	return b.GetKeyboardRepeat()
}
