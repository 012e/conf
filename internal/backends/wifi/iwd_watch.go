package wifi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
)

const (
	dbusObjectManagerIface     = "org.freedesktop.DBus.ObjectManager"
	dbusInterfacesAddedMember  = "InterfacesAdded"
	dbusInterfacesRemovedMember = "InterfacesRemoved"
)

var iwdWatchMatchOptions = [][]dbus.MatchOption{
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusPropertiesIface),
		dbus.WithMatchMember(dbusPropertiesChangedMember),
		dbus.WithMatchArg(0, iwdStationIface),
	},
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusObjectManagerIface),
		dbus.WithMatchMember(dbusInterfacesAddedMember),
	},
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusObjectManagerIface),
		dbus.WithMatchMember(dbusInterfacesRemovedMember),
	},
}

func (b *iwdBackend) Watch(ctx context.Context) (<-chan domain.WifiEvent, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	var added [][]dbus.MatchOption
	cleanupMatches := func() {
		for _, opts := range added {
			_ = conn.RemoveMatchSignal(opts...)
		}
	}

	for _, opts := range iwdWatchMatchOptions {
		if err := conn.AddMatchSignalContext(ctx, opts...); err != nil {
			cleanupMatches()
			return nil, nil, fmt.Errorf("subscribe iwd signals: %w", formatIWDError(err))
		}
		added = append(added, opts)
	}

	sigCh := make(chan *dbus.Signal, 64)
	conn.Signal(sigCh)

	eventCh := make(chan domain.WifiEvent, 32)
	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(eventCh)
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case sig, ok := <-sigCh:
				if !ok {
					return
				}
				ev, ok := mapIWDSignalToWifiEvent(sig)
				if !ok {
					continue
				}
				select {
				case eventCh <- ev:
				default:
				}
			}
		}
	})

	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(stopCh)
			conn.RemoveSignal(sigCh)
			cleanupMatches()
			wg.Wait()
		})
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		stop()
		return nil, nil, errors.New("iwd backend is closed")
	}
	prevStop := b.watchStop
	b.watchStop = stop
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}

	return eventCh, stop, nil
}

// mapIWDSignalToWifiEvent converts an iwd D-Bus signal into a
// backend-agnostic WifiEvent. Returns false for signals we do not care about.
func mapIWDSignalToWifiEvent(sig *dbus.Signal) (domain.WifiEvent, bool) {
	if sig == nil {
		return domain.WifiEvent{}, false
	}

	switch sig.Name {
	case dbusObjectManagerIface + "." + dbusInterfacesAddedMember,
		dbusObjectManagerIface + "." + dbusInterfacesRemovedMember:
		return domain.WifiEvent{Kind: domain.WifiEventStateChanged}, true

	case dbusPropertiesIface + "." + dbusPropertiesChangedMember:
		devPath := string(sig.Path)
		if !strings.HasPrefix(devPath, string(iwdBasePath)+"/") {
			return domain.WifiEvent{}, false
		}
		if len(sig.Body) < 2 {
			return domain.WifiEvent{}, false
		}
		iface, ok := sig.Body[0].(string)
		if !ok || iface != iwdStationIface {
			return domain.WifiEvent{}, false
		}
		changed, ok := sig.Body[1].(map[string]dbus.Variant)
		if !ok {
			return domain.WifiEvent{}, false
		}
		if v, hasScanning := changed["Scanning"]; hasScanning {
			if scanning, ok := v.Value().(bool); ok {
				if scanning {
					return domain.WifiEvent{Kind: domain.WifiEventScanStarted, DevicePath: devPath}, true
				}
				return domain.WifiEvent{Kind: domain.WifiEventScanFinished, DevicePath: devPath}, true
			}
		}
		if _, hasState := changed["State"]; hasState {
			return domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: devPath}, true
		}
		if _, hasNet := changed["ConnectedNetwork"]; hasNet {
			return domain.WifiEvent{Kind: domain.WifiEventStateChanged, DevicePath: devPath}, true
		}
		return domain.WifiEvent{}, false
	}

	return domain.WifiEvent{}, false
}
