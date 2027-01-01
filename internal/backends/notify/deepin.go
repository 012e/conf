package notify

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/dde"
)

const deepinName = "deepin"

// Deepin's system notification settings, by index.
const (
	deepinDND        = 0 // Do Not Disturb
	deepinDNDLocked  = 1 // only while the screen is locked
	deepinDNDByTime  = 2 // only between the start and end time
	deepinDNDStart   = 3
	deepinDNDEnd     = 4
	deepinTimeLayout = "15:04"
)

// DeepinFactory returns the registry factory for Deepin's Do Not Disturb setting.
// A nil getenv means os.Getenv.
func DeepinFactory(r execx.Runner, getenv desktop.Getenv) registry.Factory[domain.Notify] {
	return DeepinFactoryWithEnv(r, getenv, time.Now)
}

// DeepinFactoryWithEnv is DeepinFactory with an explicit clock.
func DeepinFactoryWithEnv(r execx.Runner, getenv desktop.Getenv, now func() time.Time) registry.Factory[domain.Notify] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Notify]{
		Name:     deepinName,
		Priority: 110,
		Probe:    func() registry.ProbeResult { return dde.Probe(r, getenv, dde.Notification) },
		New: func() (domain.Notify, error) {
			notifications, err := dde.Find(r, dde.Notification)
			if err != nil {
				return nil, err
			}
			return &deepinBackend{notifications: notifications, now: now}, nil
		},
	}
}

type deepinBackend struct {
	notifications dde.Endpoint
	now           func() time.Time
}

var _ domain.Notify = (*deepinBackend)(nil)

func (b *deepinBackend) setting(dst any, item int) error {
	var v struct {
		Data json.RawMessage `json:"data"`
	}
	if err := b.notifications.Query(&v, "GetSystemInfo", "u", strconv.Itoa(item)); err != nil {
		return err
	}
	if err := json.Unmarshal(v.Data, dst); err != nil {
		return fmt.Errorf("decode Deepin notification setting %d: %w", item, err)
	}
	return nil
}

func (b *deepinBackend) setFlag(item int, on bool) error {
	return b.notifications.Call("SetSystemInfo", "uv", strconv.Itoa(item), "b", strconv.FormatBool(on))
}

// Status reports whether notifications are held back now, following the server's rules
// for an unlocked screen.
func (b *deepinBackend) Status() (domain.NotifyStatus, error) {
	st := domain.NotifyStatus{Backend: deepinName}
	var dnd, locked, byTime bool
	for item, dst := range []*bool{&dnd, &locked, &byTime} {
		if err := b.setting(dst, item); err != nil {
			return st, err
		}
	}
	switch {
	case !dnd:
	case !locked && !byTime:
		st.Paused = true
	case byTime:
		var start, end string
		if err := b.setting(&start, deepinDNDStart); err != nil {
			return st, err
		}
		if err := b.setting(&end, deepinDNDEnd); err != nil {
			return st, err
		}
		// Zero-padded 24 hour times compare as strings.
		now := b.now().Format(deepinTimeLayout)
		if start < end {
			st.Paused = start <= now && now <= end
		} else {
			st.Paused = start <= now || now <= end
		}
	}
	return st, nil
}

// SetPaused switches Do Not Disturb. Pausing also turns off its "only at these times" and
// "only when locked" conditions, which would otherwise keep showing notifications.
func (b *deepinBackend) SetPaused(mode string) (bool, error) {
	return setPaused(mode, b.Status, func(paused bool) error {
		if paused {
			for _, item := range []int{deepinDNDLocked, deepinDNDByTime} {
				if err := b.setFlag(item, false); err != nil {
					return err
				}
			}
		}
		return b.setFlag(deepinDND, paused)
	})
}

// CloseAll empties the notification center, which only some Deepin releases allow.
func (b *deepinBackend) CloseAll() error {
	if err := b.notifications.Call("ClearRecords"); err != nil {
		return fmt.Errorf("this Deepin release offers no way to clear all notifications: %w", err)
	}
	return nil
}
