package notify

import (
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const dunstctlName = "dunstctl"

// DunstctlFactory returns the registry factory for Dunst's dunstctl backend.
func DunstctlFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     dunstctlName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, dunstctlName); !ok {
				return registry.Missing("dunstctl")
			}
			if _, err := r.Run(dunstctlName, "is-paused"); err != nil {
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
	out, err := b.r.Run(dunstctlName, "is-paused")
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{
		Backend: dunstctlName,
		Paused:  strings.EqualFold(strings.TrimSpace(out), "true"),
	}, nil
}

func (b *dunstBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		_, err := b.r.Run(dunstctlName, "set-paused", strconv.FormatBool(paused))
		return err
	})
}

func (b *dunstBackend) CloseAll() error {
	_, err := b.r.Run(dunstctlName, "close-all")
	return err
}
