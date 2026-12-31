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

const (
	nmAccessPointAddedMember   = "AccessPointAdded"
	nmAccessPointRemovedMember = "AccessPointRemoved"
)

var nmWatchMatchOptions = [][]dbus.MatchOption{
	{
		dbus.WithMatchSender(nmBusName),
		dbus.WithMatchInterface(dbusx.PropertiesIface),
		dbus.WithMatchMember(dbusx.PropertiesChangedMember),
		dbus.WithMatchArg(0, nmDeviceWirelessIface),
	},
	{
		dbus.WithMatchSender(nmBusName),
		dbus.WithMatchInterface(nmDeviceWirelessIface),
		dbus.WithMatchMember(nmAccessPointAddedMember),
	},
	{
		dbus.WithMatchSender(nmBusName),
		dbus.WithMatchInterface(nmDeviceWirelessIface),
		dbus.WithMatchMember(nmAccessPointRemovedMember),
	},
}

func (b *nmBackend) Watch(ctx context.Context) (<-chan domain.WifiEvent, func(), error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, nil, err
	}

	eventCh := make(chan domain.WifiEvent, 32)
	stop, err := dbusx.WatchSignals(ctx, conn, nmWatchMatchOptions, func(sig *dbus.Signal) {
		ev, ok := mapNMSignalToWifiEvent(sig)
		if !ok {
			return
		}
		if ev.Kind == domain.WifiEventScanFinished && ev.DevicePath != "" {
			b.markScanFinished(ev.DevicePath)
		}
		select {
		case eventCh <- ev:
		default:
		}
	}, func() {
		close(eventCh)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("subscribe NetworkManager signals: %w", formatNMError(err))
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		stop()
		return nil, nil, errors.New("networkmanager backend is closed")
	}
	prevStop := b.watchStop
	b.watchStop = stop
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}

	return eventCh, stop, nil
}

func (b *nmBackend) markScanFinished(devPath string) {
	b.mu.Lock()
	delete(b.scanUntil, devPath)
	b.mu.Unlock()
}

// mapNMSignalToWifiEvent converts a NetworkManager D-Bus signal into a
// backend-agnostic WifiEvent. Returns false for signals we do not care about.
func mapNMSignalToWifiEvent(sig *dbus.Signal) (domain.WifiEvent, bool) {
	if sig == nil {
		return domain.WifiEvent{}, false
	}
	devPath := string(sig.Path)
	if !strings.HasPrefix(devPath, nmDevicePathPrefix) {
		return domain.WifiEvent{}, false
	}

	switch sig.Name {
	case nmDeviceWirelessIface + "." + nmAccessPointAddedMember,
		nmDeviceWirelessIface + "." + nmAccessPointRemovedMember:
		return domain.WifiEvent{
			Kind:       domain.WifiEventStateChanged,
			DevicePath: devPath,
		}, true

	case dbusx.PropertiesIface + "." + dbusx.PropertiesChangedMember:
		if len(sig.Body) < 2 {
			return domain.WifiEvent{}, false
		}
		iface, ok := sig.Body[0].(string)
		if !ok || iface != nmDeviceWirelessIface {
			return domain.WifiEvent{}, false
		}
		changed, ok := sig.Body[1].(map[string]dbus.Variant)
		if !ok {
			return domain.WifiEvent{}, false
		}
		if _, hasLastScan := changed["LastScan"]; hasLastScan {
			return domain.WifiEvent{
				Kind:       domain.WifiEventScanFinished,
				DevicePath: devPath,
			}, true
		}
		if _, hasActive := changed["ActiveAccessPoint"]; hasActive {
			return domain.WifiEvent{
				Kind:       domain.WifiEventStateChanged,
				DevicePath: devPath,
			}, true
		}
		if _, hasMode := changed["Mode"]; hasMode {
			return domain.WifiEvent{
				Kind:       domain.WifiEventStateChanged,
				DevicePath: devPath,
			}, true
		}
		return domain.WifiEvent{}, false
	}

	return domain.WifiEvent{}, false
}
