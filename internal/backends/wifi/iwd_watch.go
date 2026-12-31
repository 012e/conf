package wifi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"

	"conf/internal/dbusx"
	"conf/internal/domain"
)

var iwdWatchMatchOptions = [][]dbus.MatchOption{
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusx.PropertiesIface),
		dbus.WithMatchMember(dbusx.PropertiesChangedMember),
		dbus.WithMatchArg(0, iwdStationIface),
	},
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusx.ObjectManagerIface),
		dbus.WithMatchMember(dbusx.InterfacesAddedMember),
	},
	{
		dbus.WithMatchSender(iwdBusName),
		dbus.WithMatchInterface(dbusx.ObjectManagerIface),
		dbus.WithMatchMember(dbusx.InterfacesRemovedMember),
	},
}

func (b *iwdBackend) Watch(ctx context.Context) (<-chan domain.WifiEvent, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	eventCh := make(chan domain.WifiEvent, 32)
	stop, err := dbusx.WatchSignals(ctx, conn, iwdWatchMatchOptions, func(sig *dbus.Signal) {
		ev, ok := mapIWDSignalToWifiEvent(sig)
		if !ok {
			return
		}
		select {
		case eventCh <- ev:
		default:
		}
	}, func() {
		close(eventCh)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("subscribe iwd signals: %w", formatIWDError(err))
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
	case dbusx.ObjectManagerIface + "." + dbusx.InterfacesAddedMember,
		dbusx.ObjectManagerIface + "." + dbusx.InterfacesRemovedMember:
		return domain.WifiEvent{Kind: domain.WifiEventStateChanged}, true

	case dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember:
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
