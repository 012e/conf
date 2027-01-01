package notify

import (
	"errors"
	"os"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/tools/cosmicconfig"
)

const (
	cosmicName   = "cosmic"
	cosmicDNDKey = "do_not_disturb"
)

// CosmicFactory returns the registry factory for COSMIC's Do Not Disturb setting.
// A nil getenv means os.Getenv.
func CosmicFactory(getenv desktop.Getenv) registry.Factory[domain.Notify] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Notify]{
		Name:     cosmicName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "COSMIC") {
				return registry.OtherDesktop("not a COSMIC session")
			}
			return registry.OK("COSMIC session")
		},
		New: func() (domain.Notify, error) {
			return &cosmicBackend{config: cosmicconfig.Open(getenv, "com.system76.CosmicNotifications")}, nil
		},
	}
}

type cosmicBackend struct {
	config cosmicconfig.Component
}

var _ domain.Notify = (*cosmicBackend)(nil)

func (b *cosmicBackend) Status() (domain.NotifyStatus, error) {
	st := domain.NotifyStatus{Backend: cosmicName}
	raw, ok, err := b.config.Read(cosmicDNDKey)
	if err != nil || !ok {
		return st, err
	}
	st.Paused, err = cosmicconfig.Bool(raw)
	return st, err
}

func (b *cosmicBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		return b.config.Write(cosmicDNDKey, strconv.FormatBool(paused))
	})
}

func (b *cosmicBackend) CloseAll() error {
	return errors.New("COSMIC offers no way for other programs to close all notifications")
}
