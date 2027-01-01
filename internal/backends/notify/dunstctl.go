package notify

import (
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "dunstctl"

// DunstctlFactory returns the registry factory for Dunst's dunstctl backend.
func DunstctlFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     backendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Missing("dunstctl")
			}
			if _, err := r.Run(backendName, "is-paused"); err != nil {
				return registry.Unreachable("dunstctl", "dunst daemon unavailable: "+err.Error())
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
	out, err := b.r.Run(backendName, "is-paused")
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{
		Backend: backendName,
		Paused:  strings.EqualFold(strings.TrimSpace(out), "true"),
	}, nil
}

func (b *dunstBackend) SetPaused(mode string) (bool, error) {
	parsed, err := domain.ParseSwitchModeWith(mode, "pause", []string{"pause", "paused"}, []string{"resume", "unpause"})
	if err != nil {
		return false, err
	}
	var cmd string
	switch parsed {
	case domain.SwitchOn:
		cmd = "true"
	case domain.SwitchOff:
		cmd = "false"
	default:
		cmd = "toggle"
	}
	if _, err := b.r.Run(backendName, "set-paused", cmd); err != nil {
		return false, err
	}
	st, err := b.Status()
	return st.Paused, err
}

func (b *dunstBackend) CloseAll() error {
	_, err := b.r.Run(backendName, "close-all")
	return err
}
