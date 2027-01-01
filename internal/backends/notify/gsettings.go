package notify

import (
	"errors"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

const (
	gnomeSchema = "org.gnome.desktop.notifications"
	bannersKey  = "show-banners"
)

// gsettingsSwitch is a desktop's boolean Do Not Disturb key.
type gsettingsSwitch struct {
	name, label, schema, key string
	desktops                 []string
	// inverted means the key shows notifications rather than silencing them.
	inverted bool
}

// GsettingsFactory returns the registry factory for GNOME's Do Not Disturb setting.
func GsettingsFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return GsettingsFactoryWithEnv(r, nil)
}

// GsettingsFactoryWithEnv is GsettingsFactory with an explicit environment lookup.
func GsettingsFactoryWithEnv(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	f := gsettingsFactory(r, getenv, gsettingsSwitch{
		name: gsettings.Tool, label: "GNOME", schema: gnomeSchema, key: bannersKey,
		desktops: []string{"gnome"}, inverted: true,
	})
	probe := f.Probe
	f.Probe = func() registry.ProbeResult {
		// Budgie also calls itself GNOME but has its own notification server.
		if desktop.Is(getenv, "budgie") {
			return registry.NotApplicable("Budgie does not read GNOME's notification switch (use the budgie backend)")
		}
		return probe()
	}
	return f
}

// CinnamonFactory returns the registry factory for Cinnamon's notification switch.
func CinnamonFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return CinnamonFactoryWithEnv(r, nil)
}

// CinnamonFactoryWithEnv is CinnamonFactory with an explicit environment lookup.
func CinnamonFactoryWithEnv(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	return gsettingsFactory(r, getenv, gsettingsSwitch{
		name: "cinnamon", label: "Cinnamon", schema: "org.cinnamon.desktop.notifications", key: "display-notifications",
		desktops: []string{"x-cinnamon", "cinnamon"}, inverted: true,
	})
}

// MateFactory returns the registry factory for MATE's Do Not Disturb setting.
func MateFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return MateFactoryWithEnv(r, nil)
}

// MateFactoryWithEnv is MateFactory with an explicit environment lookup.
func MateFactoryWithEnv(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	return gsettingsFactory(r, getenv, gsettingsSwitch{
		name: "mate", label: "MATE", schema: "org.mate.NotificationDaemon", key: "do-not-disturb",
		desktops: []string{"mate"},
	})
}

// PantheonFactory returns the registry factory for Pantheon's Do Not Disturb setting.
func PantheonFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return PantheonFactoryWithEnv(r, nil)
}

// PantheonFactoryWithEnv is PantheonFactory with an explicit environment lookup.
func PantheonFactoryWithEnv(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	return gsettingsFactory(r, getenv, gsettingsSwitch{
		name: "pantheon", label: "Pantheon", schema: "io.elementary.notifications", key: "do-not-disturb",
		desktops: []string{"pantheon"},
	})
}

func gsettingsFactory(r execx.Runner, getenv desktop.Getenv, s gsettingsSwitch) registry.Factory[domain.Notify] {
	client := gsettings.New(r)
	return registry.Factory[domain.Notify]{
		Name:     s.name,
		Priority: 120,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, s.desktops...) {
				return registry.OtherDesktop("not a " + s.label + " session")
			}
			return client.Probe(s.schema)
		},
		New: func() (domain.Notify, error) {
			return &gsettingsBackend{client: client, s: s}, nil
		},
	}
}

type gsettingsBackend struct {
	client gsettings.Client
	s      gsettingsSwitch
}

var _ domain.Notify = (*gsettingsBackend)(nil)

func (b *gsettingsBackend) Status() (domain.NotifyStatus, error) {
	on, err := b.client.Bool(b.s.schema, b.s.key)
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{Backend: b.s.name, Paused: on != b.s.inverted}, nil
}

func (b *gsettingsBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		return b.client.SetBool(b.s.schema, b.s.key, paused != b.s.inverted)
	})
}

func (b *gsettingsBackend) CloseAll() error {
	return errors.New(b.s.label + " offers no way for other programs to clear all notifications")
}
