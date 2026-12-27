package notify

import (
	"fmt"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// DunstctlFactory returns the registry factory for Dunst's dunstctl backend.
func DunstctlFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     "dunstctl",
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, "dunstctl"); !ok {
				return registry.Fail("dunstctl not found in PATH")
			}
			if _, err := r.Run("dunstctl", "is-paused"); err != nil {
				return registry.Fail("dunst daemon unavailable: " + err.Error())
			}
			return registry.OK("dunst daemon active")
		},
		New: func() (domain.Notify, error) {
			return &dunstBackend{r: r}, nil
		},
	}
}

type dunstBackend struct {
	r execx.Runner
}

var _ domain.Notify = (*dunstBackend)(nil)

func (b *dunstBackend) Status() (domain.NotifyStatus, error) {
	out, err := b.r.Run("dunstctl", "is-paused")
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{
		Backend: "dunstctl",
		Paused:  strings.EqualFold(strings.TrimSpace(out), "true"),
	}, nil
}

func (b *dunstBackend) SetPaused(mode string) (bool, error) {
	var cmd string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "true", "pause", "paused":
		cmd = "true"
	case "off", "false", "resume", "unpause":
		cmd = "false"
	case "", "toggle":
		cmd = "toggle"
	default:
		return false, fmt.Errorf("invalid pause mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("dunstctl", "set-paused", cmd); err != nil {
		return false, err
	}
	st, err := b.Status()
	return st.Paused, err
}

func (b *dunstBackend) CloseAll() error {
	_, err := b.r.Run("dunstctl", "close-all")
	return err
}
