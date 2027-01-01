package notify

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

const (
	swayncName = "swaync"
	swayncTool = "swaync-client"
)

// SwayncFactory returns the registry factory for SwayNotificationCenter.
func SwayncFactory(r execx.Runner) registry.Factory[domain.Notify] {
	b := &swayncBackend{r: r}
	return registry.Factory[domain.Notify]{
		Name:     swayncName,
		Priority: 90,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, swayncTool); !ok {
				return registry.Missing(swayncTool)
			}
			// Calling swaync-client would start an installed but unused daemon through D-Bus activation.
			if owned, err := busctl.HasOwner(r, "org.erikreider.swaync.cc"); err == nil && !owned {
				return registry.Unreachable(swayncTool, "swaync daemon is not running")
			}
			if _, err := b.Status(); err != nil {
				return registry.Unreachable(swayncTool, "swaync daemon unavailable: "+err.Error())
			}
			return registry.OK("swaync daemon active")
		},
		New: func() (domain.Notify, error) {
			return b, nil
		},
	}
}

type swayncBackend struct {
	r execx.Runner
}

var _ domain.Notify = (*swayncBackend)(nil)

// run passes --skip-wait, without which swaync-client waits forever for a stopped daemon.
func (b *swayncBackend) run(flag string) (string, error) {
	return b.r.Run(swayncTool, flag, "--skip-wait")
}

func (b *swayncBackend) Status() (domain.NotifyStatus, error) {
	out, err := b.run("--get-dnd")
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	paused, err := strconv.ParseBool(strings.TrimSpace(out))
	if err != nil {
		return domain.NotifyStatus{}, fmt.Errorf("parse %s --get-dnd: %w", swayncTool, err)
	}
	return domain.NotifyStatus{Backend: swayncName, Paused: paused}, nil
}

func (b *swayncBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		flag := "--dnd-off"
		if paused {
			flag = "--dnd-on"
		}
		_, err := b.run(flag)
		return err
	})
}

func (b *swayncBackend) CloseAll() error {
	_, err := b.run("--close-all")
	return err
}
