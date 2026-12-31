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
	dbusPropertiesIface         = "org.freedesktop.DBus.Properties"
	dbusPropertiesChangedMember = "PropertiesChanged"
	nmAccessPointAddedMember    = "AccessPointAdded"
	nmAccessPointRemovedMember  = "AccessPointRemoved"
)

var nmWatchMatchOptions = [][]dbus.MatchOption{
	{
		dbus.WithMatchSender(nmBusName),
		dbus.WithMatchInterface(dbusPropertiesIface),
		dbus.WithMatchMember(dbusPropertiesChangedMember),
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

	var added [][]dbus.MatchOption
	cleanupMatches := func() {
		for _, opts := range added {
			_ = conn.RemoveMatchSignal(opts...)
		}
	}

	for _, opts := range nmWatchMatchOptions {
		if err := conn.AddMatchSignalContext(ctx, opts...); err != nil {
			cleanupMatches()
			return nil, nil, fmt.Errorf("subscribe NetworkManager signals: %w", formatNMError(err))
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
				ev, ok := mapNMSignalToWifiEvent(sig)
				if !ok {
					continue
				}
				if ev.Kind == domain.WifiEventScanFinished && ev.DevicePath != "" {
					b.markScanFinished(ev.DevicePath)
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

	case dbusPropertiesIface + "." + dbusPropertiesChangedMember:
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
