package notify

import (
	"errors"
	"os"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/xfconf"
)

const (
	xfceBackendName = "xfce"
	xfceChannel     = "xfce4-notifyd"
	xfceDNDProp     = "/do-not-disturb"
	xfceBus         = "org.xfce.Notifyd"
	notifyBus       = "org.freedesktop.Notifications"
)

// XfceFactory returns the registry factory for xfce4-notifyd.
func XfceFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return XfceFactoryWithEnv(r, os.Getenv)
}

// XfceFactoryWithEnv is XfceFactory with a custom environment lookup.
func XfceFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     xfceBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "xfce", "lxde") {
				return registry.OtherDesktop("not an Xfce or LXDE session")
			}
			if res := xfconf.Probe(r); !res.OK {
				return res
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if owned, err := busctl.HasOwner(r, xfceBus); err != nil || !owned {
				return registry.Unreachable(xfceChannel, "xfce4-notifyd is not running")
			}
			return registry.OK("xfce4-notifyd is running")
		},
		New: func() (domain.Notify, error) { return &xfceNotify{r: r, c: xfconf.New(r)}, nil },
	}
}

type xfceNotify struct {
	r execx.Runner
	c xfconf.Client
}

// Status implements domain.Notify.
func (b *xfceNotify) Status() (domain.NotifyStatus, error) {
	paused, err := b.c.Bool(xfceChannel, xfceDNDProp, false)
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	return domain.NotifyStatus{Backend: xfceBackendName, Paused: paused}, nil
}

// SetPaused implements domain.Notify.
func (b *xfceNotify) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(on bool) error { return b.c.SetBool(xfceChannel, xfceDNDProp, on) })
}

// CloseAll implements domain.Notify by clearing the notification log. xfce4-notifyd
// cannot close popups that are already on screen.
func (b *xfceNotify) CloseAll() error {
	logged, err := b.c.Bool(xfceChannel, "/notification-log", false)
	if err != nil {
		return err
	}
	if !logged {
		return errors.New("xfce4-notifyd cannot close popups, and its notification log is turned off so there is nothing to clear")
	}
	return busctl.User(b.r, xfceBus, "/org/xfce/Notifyd", "org.xfce.Notifyd.Log").Call("Clear")
}
