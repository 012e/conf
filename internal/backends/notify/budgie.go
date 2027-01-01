package notify

import (
	"errors"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

const budgieName = "budgie"

var _ domain.Notify = (*budgieBackend)(nil)

// BudgieFactory returns the registry factory for Budgie's Do Not Disturb switch.
func BudgieFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return BudgieFactoryWithEnv(r, nil)
}

// BudgieFactoryWithEnv is BudgieFactory with an explicit environment lookup.
func BudgieFactoryWithEnv(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	backend := &budgieBackend{obj: busctl.User(r, "org.budgie_desktop.Notifications",
		"/org/budgie_desktop/Notifications", "org.buddiesofbudgie.budgie.Dispatcher")}
	return registry.Factory[domain.Notify]{
		Name:     budgieName,
		Priority: 120,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "budgie") {
				return registry.OtherDesktop("not a Budgie session")
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if _, err := backend.Status(); err != nil {
				return registry.Unreachable(budgieName, err.Error())
			}
			return registry.OK("Budgie notification server available")
		},
		New: func() (domain.Notify, error) { return backend, nil },
	}
}

type budgieBackend struct {
	obj busctl.Object
}

func (b *budgieBackend) Status() (domain.NotifyStatus, error) {
	var paused bool
	if err := b.obj.Query(&paused, "GetDoNotDisturb"); err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{Backend: budgieName, Paused: paused}, nil
}

// SetPaused toggles only when needed, because Budgie has no method that sets the switch.
func (b *budgieBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		st, err := b.Status()
		if err != nil || st.Paused == paused {
			return err
		}
		return b.obj.Call("ToggleDoNotDisturb")
	})
}

func (b *budgieBackend) CloseAll() error {
	return errors.New("the Budgie desktop offers no way for other programs to clear all notifications")
}
