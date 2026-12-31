package dbusmock

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"conf/internal/dbusx"

	"github.com/godbus/dbus/v5"
)

const (
	bluezBusName       = "org.bluez"
	bluezAdapterIface  = "org.bluez.Adapter1"
	bluezDeviceIface   = "org.bluez.Device1"
	bluezBatteryIface  = "org.bluez.Battery1"
	bluezAgentMgrIface = "org.bluez.AgentManager1"
	bluezAgentIface    = "org.bluez.Agent1"

	errBluezDoesNotExist = "org.bluez.Error.DoesNotExist"
	errBluezAuthFailed   = "org.bluez.Error.AuthenticationFailed"
	msgAdapterNotFound   = "adapter not found"
	msgDeviceNotFound    = "device not found"
)

// BluezPairMode selects how BluezBus handles Device1.Pair calls.
type BluezPairMode int

const (
	BluezPairImmediate BluezPairMode = iota
	BluezPairConfirmPasskey
	BluezPairEnterPin
	BluezPairEnterPasskey
	BluezPairDisplayPin
	BluezPairDisplayPasskey
)

// BluezAdapter describes a mock org.bluez.Adapter1 object.
type BluezAdapter struct {
	Name         string
	Address      string
	Alias        string
	Powered      bool
	Pairable     bool
	Discoverable bool
	Discovering  bool
	Devices      []*BluezDevice
}

// BluezDevice describes a mock org.bluez.Device1 object.
type BluezDevice struct {
	Address     string
	Name        string
	Alias       string
	Icon        string
	Paired      bool
	Trusted     bool
	Connected   bool
	Battery     *byte
	PairMode    BluezPairMode
	PairPasskey uint32
	PairPin     string
}

func (a *BluezAdapter) clone() BluezAdapter {
	cp := *a
	cp.Devices = make([]*BluezDevice, 0, len(a.Devices))
	for _, d := range a.Devices {
		dc := d.clone()
		cp.Devices = append(cp.Devices, &dc)
	}
	return cp
}

func (d *BluezDevice) clone() BluezDevice {
	cp := *d
	if d.Battery != nil {
		b := *d.Battery
		cp.Battery = &b
	}
	return cp
}

func bluezAdapterPath(name string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/" + name)
}

func bluezDevicePath(adapter, addr string) dbus.ObjectPath {
	seg := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(addr, "-", "_"), ":", "_"))
	return dbus.ObjectPath(string(bluezAdapterPath(adapter)) + "/dev_" + seg)
}

// BluezBus hosts a mock org.bluez service so tests can exercise the real bluez
// backend and pairing agent over D-Bus.
type BluezBus struct {
	t    testing.TB
	addr string
	conn *dbus.Conn

	mu                 sync.Mutex
	adapters           map[string]*BluezAdapter
	stopDiscoveryCount map[string]int
	agentSender        dbus.Sender
	agentPath          dbus.ObjectPath
}

// StartBluez starts a private dbus-daemon and exports a mock org.bluez service.
func StartBluez(tb testing.TB, adapters ...*BluezAdapter) *BluezBus {
	tb.Helper()
	return StartBluezOnAddr(tb, StartPrivateBus(tb), adapters...)
}

// StartBluezOnAddr exports a mock org.bluez service on an existing bus address.
func StartBluezOnAddr(tb testing.TB, addr string, adapters ...*BluezAdapter) *BluezBus {
	tb.Helper()
	conn := DialAndOwn(tb, addr, bluezBusName)

	b := &BluezBus{
		t:                  tb,
		addr:               addr,
		conn:               conn,
		adapters:           make(map[string]*BluezAdapter, len(adapters)),
		stopDiscoveryCount: make(map[string]int),
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if err := conn.Export(&bluezObjectManager{bus: b}, dbus.ObjectPath("/"), dbusx.ObjectManagerIface); err != nil {
		tb.Fatalf("export ObjectManager: %v", err)
	}
	if err := conn.Export(&bluezAgentManager{bus: b}, dbus.ObjectPath("/org/bluez"), bluezAgentMgrIface); err != nil {
		tb.Fatalf("export AgentManager1: %v", err)
	}

	for _, a := range adapters {
		cp := a.clone()
		b.adapters[cp.Name] = &cp
		b.exportAdapter(cp.Name)
		for _, d := range cp.Devices {
			b.exportDevice(cp.Name, d.Address)
		}
	}

	return b
}

func (b *BluezBus) exportAdapter(adapter string) {
	p := bluezAdapterPath(adapter)
	if err := b.conn.Export(&bluezAdapterObj{bus: b, name: adapter}, p, bluezAdapterIface); err != nil {
		b.t.Fatalf("export Adapter1 %s: %v", p, err)
	}
	if err := b.conn.Export(&bluezAdapterProps{bus: b, name: adapter}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export Adapter Properties %s: %v", p, err)
	}
}

func (b *BluezBus) exportDevice(adapter, addr string) {
	p := bluezDevicePath(adapter, addr)
	if err := b.conn.Export(&bluezDeviceObj{bus: b, adapter: adapter, addr: addr}, p, bluezDeviceIface); err != nil {
		b.t.Fatalf("export Device1 %s: %v", p, err)
	}
	if err := b.conn.Export(&bluezDeviceProps{bus: b, adapter: adapter, addr: addr}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export Device Properties %s: %v", p, err)
	}
}

func (b *BluezBus) unexportDevice(adapter, addr string) {
	p := bluezDevicePath(adapter, addr)
	_ = b.conn.Export(nil, p, bluezDeviceIface)
	_ = b.conn.Export(nil, p, dbusx.PropertiesIface)
}

// Addr returns the D-Bus address hosting this mock service.
func (b *BluezBus) Addr() string {
	return b.addr
}

// AddDevice adds and exports a device under adapter.
func (b *BluezBus) AddDevice(adapter string, dev *BluezDevice) {
	b.mu.Lock()
	a, ok := b.adapters[adapter]
	if !ok {
		b.mu.Unlock()
		b.t.Fatalf("AddDevice: unknown adapter %q", adapter)
		return
	}
	dc := dev.clone()
	a.Devices = append(a.Devices, &dc)
	b.exportDevice(adapter, dc.Address)
	b.mu.Unlock()
}

// Adapter returns a cloned snapshot of the named adapter.
func (b *BluezBus) Adapter(name string) BluezAdapter {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.adapters[name]
	if !ok {
		b.t.Fatalf("Adapter: unknown adapter %q", name)
		return BluezAdapter{}
	}
	return a.clone()
}

// Device returns a cloned snapshot of the device matching addr on adapter.
func (b *BluezBus) Device(adapter, addr string) (BluezDevice, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.adapters[adapter]
	if !ok {
		return BluezDevice{}, false
	}
	for _, d := range a.Devices {
		if strings.EqualFold(d.Address, addr) {
			return d.clone(), true
		}
	}
	return BluezDevice{}, false
}

// AgentRegistered reports whether a pairing agent is currently registered.
func (b *BluezBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentPath != ""
}

// StopDiscoveryCount returns how many times StopDiscovery succeeded on adapter.
func (b *BluezBus) StopDiscoveryCount(adapter string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopDiscoveryCount[adapter]
}

func (b *BluezBus) findDeviceLocked(adapter, addr string) *BluezDevice {
	a, ok := b.adapters[adapter]
	if !ok {
		return nil
	}
	for _, d := range a.Devices {
		if strings.EqualFold(d.Address, addr) {
			return d
		}
	}
	return nil
}

type bluezObjectManager struct {
	bus *BluezBus
}

func (m *bluezObjectManager) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()

	objs := make(map[dbus.ObjectPath]map[string]map[string]dbus.Variant)
	for _, a := range m.bus.adapters {
		ap := bluezAdapterPath(a.Name)
		objs[ap] = map[string]map[string]dbus.Variant{
			bluezAdapterIface: {
				propAddress:    dbus.MakeVariant(a.Address),
				propAlias:      dbus.MakeVariant(a.Alias),
				propPowered:    dbus.MakeVariant(a.Powered),
				"Pairable":     dbus.MakeVariant(a.Pairable),
				"Discoverable": dbus.MakeVariant(a.Discoverable),
				"Discovering":  dbus.MakeVariant(a.Discovering),
			},
		}
		for _, d := range a.Devices {
			dp := bluezDevicePath(a.Name, d.Address)
			ifaces := map[string]map[string]dbus.Variant{
				bluezDeviceIface: {
					"Adapter":   dbus.MakeVariant(ap),
					propAddress: dbus.MakeVariant(d.Address),
					propName:    dbus.MakeVariant(d.Name),
					propAlias:   dbus.MakeVariant(d.Alias),
					"Icon":      dbus.MakeVariant(d.Icon),
					"Paired":    dbus.MakeVariant(d.Paired),
					"Trusted":   dbus.MakeVariant(d.Trusted),
					"Connected": dbus.MakeVariant(d.Connected),
				},
			}
			if d.Battery != nil {
				ifaces[bluezBatteryIface] = map[string]dbus.Variant{
					"Percentage": dbus.MakeVariant(*d.Battery),
				}
			}
			objs[dp] = ifaces
		}
	}
	return objs, nil
}

type bluezAgentManager struct {
	bus *BluezBus
}

func (m *bluezAgentManager) RegisterAgent(sender dbus.Sender, agent dbus.ObjectPath, _ string) *dbus.Error {
	m.bus.mu.Lock()
	m.bus.agentSender = sender
	m.bus.agentPath = agent
	m.bus.mu.Unlock()
	return nil
}

func (m *bluezAgentManager) UnregisterAgent(_ dbus.Sender, agent dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	if m.bus.agentPath == agent {
		m.bus.agentSender = ""
		m.bus.agentPath = ""
	}
	m.bus.mu.Unlock()
	return nil
}

type bluezAdapterObj struct {
	bus  *BluezBus
	name string
}

func (o *bluezAdapterObj) StartDiscovery() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		return dbus.NewError(errBluezDoesNotExist, []any{msgAdapterNotFound})
	}
	a.Discovering = true
	return nil
}

func (o *bluezAdapterObj) StopDiscovery() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		return dbus.NewError(errBluezDoesNotExist, []any{msgAdapterNotFound})
	}
	if !a.Discovering {
		return dbus.NewError("org.bluez.Error.Failed", []any{"No discovery started"})
	}
	a.Discovering = false
	o.bus.stopDiscoveryCount[o.name]++
	return nil
}

func (o *bluezAdapterObj) RemoveDevice(device dbus.ObjectPath) *dbus.Error {
	o.bus.mu.Lock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		o.bus.mu.Unlock()
		return dbus.NewError(errBluezDoesNotExist, []any{msgAdapterNotFound})
	}
	removedAddr := ""
	for i, d := range a.Devices {
		if bluezDevicePath(o.name, d.Address) == device {
			removedAddr = d.Address
			a.Devices = append(a.Devices[:i], a.Devices[i+1:]...)
			break
		}
	}
	if removedAddr == "" {
		o.bus.mu.Unlock()
		return dbus.NewError(errBluezDoesNotExist, []any{msgDeviceNotFound})
	}
	o.bus.unexportDevice(o.name, removedAddr)
	o.bus.mu.Unlock()
	return nil
}

type bluezAdapterProps struct {
	bus  *BluezBus
	name string
}

func (p *bluezAdapterProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != bluezAdapterIface {
		return dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	a, ok := p.bus.adapters[p.name]
	if !ok {
		return dbus.NewError(errBluezDoesNotExist, []any{msgAdapterNotFound})
	}
	b, ok := val.Value().(bool)
	if !ok {
		return dbus.NewError(errInvalidArgs, []any{msgExpectedBool})
	}
	switch prop {
	case propPowered:
		a.Powered = b
	case "Pairable":
		a.Pairable = b
	case "Discoverable":
		a.Discoverable = b
	default:
		return dbus.NewError(errUnknownProperty, []any{prop})
	}
	return nil
}

type bluezDeviceObj struct {
	bus     *BluezBus
	adapter string
	addr    string
}

func (o *bluezDeviceObj) Connect() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	d := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		return dbus.NewError(errBluezDoesNotExist, []any{msgDeviceNotFound})
	}
	d.Connected = true
	return nil
}

func (o *bluezDeviceObj) Disconnect() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	d := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		return dbus.NewError(errBluezDoesNotExist, []any{msgDeviceNotFound})
	}
	d.Connected = false
	return nil
}

func (o *bluezDeviceObj) Pair() *dbus.Error {
	o.bus.mu.Lock()
	d := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		o.bus.mu.Unlock()
		return dbus.NewError(errBluezDoesNotExist, []any{msgDeviceNotFound})
	}
	mode := d.PairMode
	passkey := d.PairPasskey
	pin := d.PairPin
	agentSender := o.bus.agentSender
	agentPath := o.bus.agentPath
	o.bus.mu.Unlock()

	if mode != BluezPairImmediate {
		if agentSender == "" || agentPath == "" {
			return dbus.NewError(errBluezAuthFailed, []any{"no agent registered"})
		}
		devPath := bluezDevicePath(o.adapter, o.addr)
		agentObj := o.bus.conn.Object(string(agentSender), agentPath)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		switch mode {
		case BluezPairConfirmPasskey:
			if err := agentObj.CallWithContext(ctx, bluezAgentIface+".RequestConfirmation", 0, devPath, passkey).Err; err != nil {
				return toDBusError(err)
			}
		case BluezPairEnterPin:
			var got string
			if err := agentObj.CallWithContext(ctx, bluezAgentIface+".RequestPinCode", 0, devPath).Store(&got); err != nil {
				return toDBusError(err)
			}
			if got != pin {
				return dbus.NewError(errBluezAuthFailed, []any{fmt.Sprintf("wrong pin %q", got)})
			}
		case BluezPairEnterPasskey:
			var got uint32
			if err := agentObj.CallWithContext(ctx, bluezAgentIface+".RequestPasskey", 0, devPath).Store(&got); err != nil {
				return toDBusError(err)
			}
			if got != passkey {
				return dbus.NewError(errBluezAuthFailed, []any{fmt.Sprintf("wrong passkey %d", got)})
			}
		case BluezPairDisplayPin:
			if err := agentObj.CallWithContext(ctx, bluezAgentIface+".DisplayPinCode", 0, devPath, pin).Err; err != nil {
				return toDBusError(err)
			}
		case BluezPairDisplayPasskey:
			if err := agentObj.CallWithContext(ctx, bluezAgentIface+".DisplayPasskey", 0, devPath, passkey, uint16(0)).Err; err != nil {
				return toDBusError(err)
			}
		}
	}

	o.bus.mu.Lock()
	if d := o.bus.findDeviceLocked(o.adapter, o.addr); d != nil {
		d.Paired = true
	}
	o.bus.mu.Unlock()
	return nil
}

type bluezDeviceProps struct {
	bus     *BluezBus
	adapter string
	addr    string
}

func (p *bluezDeviceProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != bluezDeviceIface {
		return dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	d := p.bus.findDeviceLocked(p.adapter, p.addr)
	if d == nil {
		return dbus.NewError(errBluezDoesNotExist, []any{msgDeviceNotFound})
	}
	switch prop {
	case "Trusted":
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError(errInvalidArgs, []any{msgExpectedBool})
		}
		d.Trusted = b
	case propAlias:
		s, ok := val.Value().(string)
		if !ok {
			return dbus.NewError(errInvalidArgs, []any{"expected string"})
		}
		d.Alias = s
	default:
		return dbus.NewError(errUnknownProperty, []any{prop})
	}
	return nil
}
