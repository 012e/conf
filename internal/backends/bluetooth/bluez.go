package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
	"conf/internal/registry"
)

const (
	bluezBackendName = "bluez"
	bluezBusName     = "org.bluez"
	bluezRootPath    = dbus.ObjectPath("/")
	bluezBasePath    = dbus.ObjectPath("/org/bluez")

	dbusObjectManagerGetManagedObjects = "org.freedesktop.DBus.ObjectManager.GetManagedObjects"
	dbusPropertiesSet                  = "org.freedesktop.DBus.Properties.Set"

	bluezAdapterIface      = "org.bluez.Adapter1"
	bluezDeviceIface       = "org.bluez.Device1"
	bluezBatteryIface      = "org.bluez.Battery1"
	bluezAgentManagerIface = "org.bluez.AgentManager1"
	bluezAgentIface        = "org.bluez.Agent1"

	bluezCallTimeout  = 5 * time.Second
	bluezCloseTimeout = 2 * time.Second
)

// BluezFactory returns the registry factory for the native BlueZ D-Bus backend.
func BluezFactory() registry.Factory[domain.Bluetooth] {
	return registry.Factory[domain.Bluetooth]{
		Name:     bluezBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return registry.Fail("BlueZ D-Bus unavailable: " + err.Error())
			}
			defer func() { _ = conn.Close() }()

			ctx, cancel := context.WithTimeout(context.Background(), bluezCallTimeout)
			defer cancel()

			var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
			if err := conn.Object(bluezBusName, bluezRootPath).CallWithContext(
				ctx, dbusObjectManagerGetManagedObjects, 0,
			).Store(&objs); err != nil {
				return registry.Fail("BlueZ D-Bus unavailable: " + err.Error())
			}

			adapters := parseManagedObjects(objs)
			if len(adapters) == 0 {
				return registry.Fail("BlueZ D-Bus reachable, no Bluetooth adapters found")
			}
			return registry.OK(fmt.Sprintf("BlueZ D-Bus (%d adapter(s))", len(adapters)))
		},
		New: func() (domain.Bluetooth, error) {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return nil, fmt.Errorf("connect system dbus: %w", err)
			}
			return &bluezBackend{
				conn:        conn,
				discovering: make(map[string]bool),
			}, nil
		},
	}
}

type bluezBackend struct {
	mu          sync.Mutex
	conn        *dbus.Conn
	closed      bool
	discovering map[string]bool
	agentStop   func()
}

var (
	_ domain.Bluetooth          = (*bluezBackend)(nil)
	_ domain.BluetoothManager   = (*bluezBackend)(nil)
	_ domain.BluetoothAgentHost = (*bluezBackend)(nil)
	_ domain.BluetoothCloser    = (*bluezBackend)(nil)
)

func (b *bluezBackend) getConn() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.conn == nil {
		return nil, errors.New("bluez backend is closed")
	}
	return b.conn, nil
}

func (b *bluezBackend) Status() (domain.BluetoothStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bluezCallTimeout)
	defer cancel()

	adapters, err := b.ListAdapters(ctx)
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	if len(adapters) == 0 {
		return domain.BluetoothStatus{}, errors.New("no bluetooth adapters found")
	}
	a := adapters[0]
	name := a.Alias
	if name == "" {
		name = a.Name
	}
	return domain.BluetoothStatus{
		Backend:    bluezBackendName,
		Controller: a.Address,
		Name:       name,
		Powered:    a.Powered,
	}, nil
}

func (b *bluezBackend) SetPower(mode string) (domain.BluetoothStatus, error) {
	parsed, err := domain.ParseSwitchMode(mode, "bluetooth power")
	if err != nil {
		return domain.BluetoothStatus{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), bluezCallTimeout)
	defer cancel()

	adapters, err := b.ListAdapters(ctx)
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	if len(adapters) == 0 {
		return domain.BluetoothStatus{}, errors.New("no bluetooth adapters found")
	}
	a := adapters[0]

	var on bool
	switch parsed {
	case domain.SwitchOn:
		on = true
	case domain.SwitchOff:
		on = false
	case domain.SwitchToggle:
		on = !a.Powered
	}

	if err := b.SetAdapterPower(ctx, a.Name, on); err != nil {
		return domain.BluetoothStatus{}, err
	}
	return b.Status()
}

func (b *bluezBackend) ListAdapters(ctx context.Context) ([]domain.BluetoothAdapter, error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, err
	}
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := conn.Object(bluezBusName, bluezRootPath).CallWithContext(
		ctx, dbusObjectManagerGetManagedObjects, 0,
	).Store(&objs); err != nil {
		return nil, err
	}
	return parseManagedObjects(objs), nil
}

func (b *bluezBackend) setProperty(ctx context.Context, objPath dbus.ObjectPath, iface, prop string, val any) error {
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return conn.Object(bluezBusName, objPath).CallWithContext(
		ctx, dbusPropertiesSet, 0, iface, prop, dbus.MakeVariant(val),
	).Err
}

func (b *bluezBackend) SetAdapterPower(ctx context.Context, adapter string, on bool) error {
	p, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, bluezAdapterIface, "Powered", on)
}

func (b *bluezBackend) SetAdapterPairable(ctx context.Context, adapter string, on bool) error {
	p, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, bluezAdapterIface, "Pairable", on)
}

func (b *bluezBackend) SetAdapterDiscoverable(ctx context.Context, adapter string, on bool) error {
	p, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, bluezAdapterIface, "Discoverable", on)
}

func (b *bluezBackend) StartDiscovery(ctx context.Context, adapter string) error {
	p, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	if err := conn.Object(bluezBusName, p).CallWithContext(
		ctx, bluezAdapterIface+".StartDiscovery", 0,
	).Err; err != nil {
		return err
	}
	b.mu.Lock()
	if !b.closed {
		b.discovering[adapter] = true
	}
	b.mu.Unlock()
	return nil
}

func (b *bluezBackend) StopDiscovery(ctx context.Context, adapter string) error {
	p, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	err = conn.Object(bluezBusName, p).CallWithContext(
		ctx, bluezAdapterIface+".StopDiscovery", 0,
	).Err
	if err != nil && !strings.Contains(err.Error(), "No discovery started") {
		return err
	}
	b.mu.Lock()
	delete(b.discovering, adapter)
	b.mu.Unlock()
	return nil
}

func (b *bluezBackend) ConnectDevice(ctx context.Context, adapter, address string) error {
	p, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return classifyBluezConnectError(err)
	}
	err = conn.Object(bluezBusName, p).CallWithContext(
		ctx, bluezDeviceIface+".Connect", 0,
	).Err
	return classifyBluezConnectError(err)
}

func (b *bluezBackend) DisconnectDevice(ctx context.Context, adapter, address string) error {
	p, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return conn.Object(bluezBusName, p).CallWithContext(
		ctx, bluezDeviceIface+".Disconnect", 0,
	).Err
}

func (b *bluezBackend) PairDevice(ctx context.Context, adapter, address string) error {
	p, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return conn.Object(bluezBusName, p).CallWithContext(
		ctx, bluezDeviceIface+".Pair", 0,
	).Err
}

func (b *bluezBackend) RemoveDevice(ctx context.Context, adapter, address string) error {
	ap, err := adapterObjectPath(adapter)
	if err != nil {
		return err
	}
	dp, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return conn.Object(bluezBusName, ap).CallWithContext(
		ctx, bluezAdapterIface+".RemoveDevice", 0, dp,
	).Err
}

func (b *bluezBackend) SetDeviceTrusted(ctx context.Context, adapter, address string, trusted bool) error {
	p, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, bluezDeviceIface, "Trusted", trusted)
}

func (b *bluezBackend) SetDeviceAlias(ctx context.Context, adapter, address, alias string) error {
	p, err := deviceObjectPath(adapter, address)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, bluezDeviceIface, "Alias", alias)
}

func (b *bluezBackend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true

	stop := b.agentStop
	b.agentStop = nil

	activeAdapters := make([]string, 0, len(b.discovering))
	for a := range b.discovering {
		activeAdapters = append(activeAdapters, a)
	}
	clear(b.discovering)

	conn := b.conn
	b.conn = nil
	b.mu.Unlock()

	if stop != nil {
		stop()
	}

	if conn != nil {
		if len(activeAdapters) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), bluezCloseTimeout)
			defer cancel()
			for _, adapter := range activeAdapters {
				if p, err := adapterObjectPath(adapter); err == nil {
					_ = conn.Object(bluezBusName, p).CallWithContext(
						ctx, bluezAdapterIface+".StopDiscovery", 0,
					).Err
				}
			}
		}
		return conn.Close()
	}
	return nil
}

func adapterObjectPath(adapter string) (dbus.ObjectPath, error) {
	if adapter == "" || strings.TrimSpace(adapter) == "" || adapter == "." || strings.Contains(adapter, "/") || strings.Contains(adapter, "..") {
		return "", fmt.Errorf("invalid bluetooth adapter name: %q", adapter)
	}
	return dbus.ObjectPath("/org/bluez/" + adapter), nil
}

func deviceObjectPath(adapter, address string) (dbus.ObjectPath, error) {
	ap, err := adapterObjectPath(adapter)
	if err != nil {
		return "", err
	}
	if !domain.IsBluetoothMACAlias(address) {
		return "", fmt.Errorf("invalid bluetooth device address: %q", address)
	}
	devSeg := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(address, "-", "_"), ":", "_"))
	return dbus.ObjectPath(string(ap) + "/dev_" + devSeg), nil
}

func parseManagedObjects(objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant) []domain.BluetoothAdapter {
	byPath := make(map[dbus.ObjectPath]*domain.BluetoothAdapter)

	for objPath, ifaces := range objs {
		props, ok := ifaces[bluezAdapterIface]
		if !ok {
			continue
		}
		name := path.Base(string(objPath))
		alias := variantString(props, "Alias")
		if alias == "" {
			alias = name
		}
		byPath[objPath] = &domain.BluetoothAdapter{
			Name:         name,
			Address:      variantString(props, "Address"),
			Alias:        alias,
			Powered:      variantBool(props, "Powered"),
			Pairable:     variantBool(props, "Pairable"),
			Discoverable: variantBool(props, "Discoverable"),
			Discovering:  variantBool(props, "Discovering"),
			Devices:      []domain.BluetoothDevice{},
		}
	}

	for _, ifaces := range objs {
		props, ok := ifaces[bluezDeviceIface]
		if !ok {
			continue
		}
		adapterPath := dbus.ObjectPath(variantString(props, "Adapter"))
		adapter, ok := byPath[adapterPath]
		if !ok {
			continue
		}
		addr := variantString(props, "Address")
		devName := variantString(props, "Name")
		alias := variantString(props, "Alias")
		if alias == "" {
			if devName != "" {
				alias = devName
			} else {
				alias = addr
			}
		}
		dev := domain.BluetoothDevice{
			Address:   addr,
			Name:      devName,
			Alias:     alias,
			Icon:      variantString(props, "Icon"),
			Paired:    variantBool(props, "Paired"),
			Trusted:   variantBool(props, "Trusted"),
			Connected: variantBool(props, "Connected"),
		}
		if battProps, hasBatt := ifaces[bluezBatteryIface]; hasBatt {
			if pct, ok := variantByte(battProps, "Percentage"); ok {
				v := int(pct)
				dev.BatteryPercentage = &v
			}
		}
		adapter.Devices = append(adapter.Devices, dev)
	}

	adapters := make([]domain.BluetoothAdapter, 0, len(byPath))
	for _, a := range byPath {
		sort.Slice(a.Devices, func(i, j int) bool {
			return a.Devices[i].Address < a.Devices[j].Address
		})
		adapters = append(adapters, *a)
	}
	sort.Slice(adapters, func(i, j int) bool {
		return adapters[i].Name < adapters[j].Name
	})
	return adapters
}

func variantString(props map[string]dbus.Variant, key string) string {
	v, ok := props[key]
	if !ok {
		return ""
	}
	switch val := v.Value().(type) {
	case string:
		return val
	case dbus.ObjectPath:
		return string(val)
	default:
		return ""
	}
}

func variantBool(props map[string]dbus.Variant, key string) bool {
	v, ok := props[key]
	if !ok {
		return false
	}
	b, _ := v.Value().(bool)
	return b
}

func variantByte(props map[string]dbus.Variant, key string) (byte, bool) {
	v, ok := props[key]
	if !ok {
		return 0, false
	}
	b, ok := v.Value().(byte)
	return b, ok
}
