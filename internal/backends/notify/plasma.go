package notify

import (
	"errors"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/kconfig"
)

const (
	plasmaName = "plasma"
	untilKey   = "Until"
	// KConfig stores a local QDateTime as "year,month,day,hour,minute,second[.msec]".
	kconfigTime = "2006,1,2,15,4,5"
)

// PlasmaFactory returns the registry factory for Plasma's Do Not Disturb setting.
func PlasmaFactory(r execx.Runner) registry.Factory[domain.Notify] {
	return PlasmaFactoryWithEnv(r, nil, time.Now)
}

// PlasmaFactoryWithEnv is PlasmaFactory with an explicit environment lookup and clock.
func PlasmaFactoryWithEnv(r execx.Runner, getenv desktop.Getenv, now func() time.Time) registry.Factory[domain.Notify] {
	return registry.Factory[domain.Notify]{
		Name:     plasmaName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(getenv); !res.OK {
				return res
			}
			plasma := desktop.PlasmaVersion(getenv, r.LookPath)
			// Plasma 5 needs busctl to tell plasmashell about a change.
			if plasma == 5 {
				if res := busctl.Probe(r); !res.OK {
					return res
				}
			}
			return kconfig.Probe(r, plasma)
		},
		New: func() (domain.Notify, error) {
			// The notification makes the running plasmashell reload the file.
			plasma := desktop.PlasmaVersion(getenv, r.LookPath)
			dnd := kconfig.Open(r, "plasmanotifyrc").ForPlasma(plasma).WithNotify().Group("DoNotDisturb")
			return &plasmaBackend{dnd: dnd, now: now}, nil
		},
	}
}

type plasmaBackend struct {
	dnd kconfig.Group
	now func() time.Time
}

var _ domain.Notify = (*plasmaBackend)(nil)

// Status reports only the user's Do Not Disturb switch. Plasma can also hold back
// notifications while apps ask for it or the screen is shared, mirrored or fullscreen.
func (b *plasmaBackend) Status() (domain.NotifyStatus, error) {
	raw, err := b.dnd.String(untilKey, "")
	if err != nil {
		return domain.NotifyStatus{}, err
	}
	now := b.now()
	return domain.NotifyStatus{Backend: plasmaName, Paused: parseKConfigTime(raw, now.Location()).After(now)}, nil
}

// parseKConfigTime returns the zero time for unset or invalid values, which Plasma ignores too.
// A seventh field names the time zone; without it the time is in loc.
func parseKConfigTime(raw string, loc *time.Location) time.Time {
	fields := strings.Split(raw, ",")
	if len(fields) == 7 {
		zone, err := time.LoadLocation(fields[6])
		if err != nil {
			return time.Time{}
		}
		fields, loc = fields[:6], zone
	}
	t, err := time.ParseInLocation(kconfigTime, strings.Join(fields, ","), loc)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (b *plasmaBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		if !paused {
			return b.dnd.Delete(untilKey)
		}
		// Plasma's own "until manually disabled" is a date one year ahead.
		return b.dnd.SetString(untilKey, b.now().AddDate(1, 0, 0).Format(kconfigTime))
	})
}

func (b *plasmaBackend) CloseAll() error {
	return errors.New("KDE Plasma offers no way for other programs to close all notifications")
}
