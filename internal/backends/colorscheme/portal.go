package colorscheme

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/tools/busctl"
)

const (
	appearanceNamespace = "org.freedesktop.appearance"
	colorSchemeKey      = "color-scheme"

	// The portal updates asynchronously, so a fresh write takes a moment to show up.
	pollAttempts = 10
	pollInterval = 100 * time.Millisecond
)

// portal reads the color scheme that apps see. It is read-only.
type portal struct {
	r     execx.Runner
	sleep func(time.Duration)
}

func (p portal) read() (domain.ColorSchemePreference, error) {
	if res := busctl.Probe(p.r); !res.OK {
		return "", errors.New(res.Reason)
	}
	obj := busctl.User(p.r, "org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings")

	var v variant
	if err := obj.Query(&v, "ReadOne", "ss", appearanceNamespace, colorSchemeKey); err != nil {
		// Portals before 1.17 only have Read, which wraps the value in a second variant.
		if err := obj.Query(&v, "Read", "ss", appearanceNamespace, colorSchemeKey); err != nil {
			return "", err
		}
	}
	for v.Type == "v" {
		var inner variant
		if err := json.Unmarshal(v.Data, &inner); err != nil {
			return "", fmt.Errorf("decode portal color scheme: %w", err)
		}
		v = inner
	}
	var n uint32
	if err := json.Unmarshal(v.Data, &n); err != nil {
		return "", fmt.Errorf("decode portal color scheme: %w", err)
	}
	// The portal spec treats unknown values as no preference.
	switch n {
	case 1:
		return domain.ColorSchemeDark, nil
	case 2:
		return domain.ColorSchemeLight, nil
	}
	return domain.ColorSchemeDefault, nil
}

type variant struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// check fills st.Portal, reading up to attempts times until it agrees with st.Scheme.
// A missing or disagreeing portal is only a warning: apps that read the setting directly still follow.
func (p portal) check(st *domain.ColorSchemeState, attempts int) {
	var (
		seen domain.ColorSchemePreference
		err  error
	)
	for i := range attempts {
		if i > 0 {
			p.sleep(pollInterval)
		}
		if seen, err = p.read(); err != nil || seen == st.Scheme {
			break
		}
	}
	if err != nil {
		st.Warnings = append(st.Warnings, fmt.Sprintf("could not check the desktop portal, so apps that rely on it may not see the color scheme: %v", err))
		return
	}
	st.Portal = seen
	if seen != st.Scheme {
		st.Warnings = append(st.Warnings, fmt.Sprintf("the desktop portal reports %s instead of %s, so apps may not see the change", seen, st.Scheme))
	}
}
