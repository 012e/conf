//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	fakeBluezBusName         = "org.bluez"
	fakeBluezObjectManager   = "org.freedesktop.DBus.ObjectManager"
	fakeBluezPropertiesIface = "org.freedesktop.DBus.Properties"
	fakeBluezAdapterIface    = "org.bluez.Adapter1"
	fakeBluezDeviceIface     = "org.bluez.Device1"
	fakeBluezBatteryIface    = "org.bluez.Battery1"
	fakeBluezAgentMgrIface   = "org.bluez.AgentManager1"
	fakeBluezAgentIface      = "org.bluez.Agent1"
)

type fakeBluezPairMode int

const (
	pairImmediate fakeBluezPairMode = iota
	pairConfirmPasskey
	pairEnterPin
	pairEnterPasskey
	pairDisplayPin
	pairDisplayPasskey
)

type fakeBluezAdapter struct {
	Name         string
	Address      string
	Alias        string
	Powered      bool
	Pairable     bool
	Discoverable bool
	Discovering  bool
	Devices      []*fakeBluezDevice
}

type fakeBluezDevice struct {
	Address     string
	Name        string
	Alias       string
	Icon        string
	Paired      bool
	Trusted     bool
	Connected   bool
	Battery     *byte
	PairMode    fakeBluezPairMode
	PairPasskey uint32
	PairPin     string
}

func (a *fakeBluezAdapter) clone() fakeBluezAdapter {
	cp := *a
	cp.Devices = make([]*fakeBluezDevice, 0, len(a.Devices))
	for _, d := range a.Devices {
		dc := *d
		if d.Battery != nil {
			b := *d.Battery
			dc.Battery = &b
		}
		cp.Devices = append(cp.Devices, &dc)
	}
	return cp
}

func (d *fakeBluezDevice) clone() fakeBluezDevice {
	cp := *d
	if d.Battery != nil {
		b := *d.Battery
		cp.Battery = &b
	}
	return cp
}

func fakeAdapterPath(name string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/" + name)
}

func fakeDevicePath(adapter, addr string) dbus.ObjectPath {
	seg := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(addr, "-", "_"), ":", "_"))
	return dbus.ObjectPath(string(fakeAdapterPath(adapter)) + "/dev_" + seg)
}

func startPrivateDBus(t *testing.T) string {
	t.Helper()
	requireTool(t, "dbus-daemon")

	tmpDir := t.TempDir()
	confPath := filepath.Join(tmpDir, "dbus.conf")
	conf := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
  "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`, tmpDir)
	if err := os.WriteFile(confPath, []byte(conf), 0o600); err != nil {
		t.Fatalf("write private dbus config: %v", err)
	}

	cmd := exec.CommandContext(t.Context(), "dbus-daemon", "--config-file="+confPath, "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("dbus-daemon stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dbus-daemon: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			addrCh <- strings.TrimSpace(sc.Text())
			return
		}
		if err := sc.Err(); err != nil {
			errCh <- err
			return
		}
		errCh <- fmt.Errorf("dbus-daemon exited before printing address")
	}()

	select {
	case addr := <-addrCh:
		if addr == "" {
			t.Fatal("dbus-daemon printed empty address")
		}
		return addr
	case err := <-errCh:
		t.Fatalf("read dbus-daemon address: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dbus-daemon address")
	}
	return ""
}

// fakeBluezBus hosts a private dbus-daemon with a mock org.bluez service so
// E2E tests can exercise the real bluez backend and pairing agent over D-Bus.
type fakeBluezBus struct {
	t    *testing.T
	addr string
	conn *dbus.Conn

	mu                 sync.Mutex
	adapters           map[string]*fakeBluezAdapter
	stopDiscoveryCount map[string]int
	agentSender        dbus.Sender
	agentPath          dbus.ObjectPath
}

func startFakeBluez(t *testing.T, adapters ...*fakeBluezAdapter) *fakeBluezBus {
	t.Helper()
	addr := startPrivateDBus(t)

	conn, err := dbus.Dial(addr)
	if err != nil {
		t.Fatalf("dial private dbus %q: %v", addr, err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		t.Fatalf("auth private dbus: %v", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		t.Fatalf("hello private dbus: %v", err)
	}

	reply, err := conn.RequestName(fakeBluezBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("request name %s: %v", fakeBluezBusName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		t.Fatalf("request name %s got reply %d, want primary owner", fakeBluezBusName, reply)
	}

	b := &fakeBluezBus{
		t:                  t,
		addr:               addr,
		conn:               conn,
		adapters:           make(map[string]*fakeBluezAdapter, len(adapters)),
		stopDiscoveryCount: make(map[string]int),
	}

	t.Cleanup(func() {
		_ = conn.Close()
	})

	if err := conn.Export(&fakeObjectManager{bus: b}, dbus.ObjectPath("/"), fakeBluezObjectManager); err != nil {
		t.Fatalf("export ObjectManager: %v", err)
	}
	if err := conn.Export(&fakeAgentManager{bus: b}, dbus.ObjectPath("/org/bluez"), fakeBluezAgentMgrIface); err != nil {
		t.Fatalf("export AgentManager1: %v", err)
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

func (b *fakeBluezBus) exportAdapter(adapter string) {
	p := fakeAdapterPath(adapter)
	if err := b.conn.Export(&fakeAdapterObj{bus: b, name: adapter}, p, fakeBluezAdapterIface); err != nil {
		b.t.Fatalf("export Adapter1 %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeAdapterProps{bus: b, name: adapter}, p, fakeBluezPropertiesIface); err != nil {
		b.t.Fatalf("export Adapter Properties %s: %v", p, err)
	}
}

func (b *fakeBluezBus) exportDevice(adapter, addr string) {
	p := fakeDevicePath(adapter, addr)
	if err := b.conn.Export(&fakeDeviceObj{bus: b, adapter: adapter, addr: addr}, p, fakeBluezDeviceIface); err != nil {
		b.t.Fatalf("export Device1 %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeDeviceProps{bus: b, adapter: adapter, addr: addr}, p, fakeBluezPropertiesIface); err != nil {
		b.t.Fatalf("export Device Properties %s: %v", p, err)
	}
}

func (b *fakeBluezBus) unexportDevice(adapter, addr string) {
	p := fakeDevicePath(adapter, addr)
	_ = b.conn.Export(nil, p, fakeBluezDeviceIface)
	_ = b.conn.Export(nil, p, fakeBluezPropertiesIface)
}

func (b *fakeBluezBus) EnvOption() envOption {
	return withEnv("DBUS_SYSTEM_BUS_ADDRESS", b.addr)
}

func (b *fakeBluezBus) AddDevice(adapter string, dev *fakeBluezDevice) {
	b.mu.Lock()
	a, ok := b.adapters[adapter]
	if !ok {
		b.mu.Unlock()
		b.t.Fatalf("AddDevice: unknown adapter %q", adapter)
		return
	}
	dc := dev.clone()
	a.Devices = append(a.Devices, &dc)
	b.mu.Unlock()
	b.exportDevice(adapter, dc.Address)
}

func (b *fakeBluezBus) Adapter(name string) fakeBluezAdapter {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.adapters[name]
	if !ok {
		b.t.Fatalf("Adapter: unknown adapter %q", name)
		return fakeBluezAdapter{}
	}
	return a.clone()
}

func (b *fakeBluezBus) Device(adapter, addr string) (fakeBluezDevice, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.adapters[adapter]
	if !ok {
		return fakeBluezDevice{}, false
	}
	for _, d := range a.Devices {
		if strings.EqualFold(d.Address, addr) {
			return d.clone(), true
		}
	}
	return fakeBluezDevice{}, false
}

func (b *fakeBluezBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentPath != ""
}

func (b *fakeBluezBus) StopDiscoveryCount(adapter string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopDiscoveryCount[adapter]
}

func (b *fakeBluezBus) findDeviceLocked(adapter, addr string) (*fakeBluezAdapter, *fakeBluezDevice, int) {
	a, ok := b.adapters[adapter]
	if !ok {
		return nil, nil, -1
	}
	for i, d := range a.Devices {
		if strings.EqualFold(d.Address, addr) {
			return a, d, i
		}
	}
	return a, nil, -1
}

type fakeObjectManager struct {
	bus *fakeBluezBus
}

func (m *fakeObjectManager) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()

	objs := make(map[dbus.ObjectPath]map[string]map[string]dbus.Variant)
	for _, a := range m.bus.adapters {
		ap := fakeAdapterPath(a.Name)
		objs[ap] = map[string]map[string]dbus.Variant{
			fakeBluezAdapterIface: {
				"Address":      dbus.MakeVariant(a.Address),
				"Alias":        dbus.MakeVariant(a.Alias),
				"Powered":      dbus.MakeVariant(a.Powered),
				"Pairable":     dbus.MakeVariant(a.Pairable),
				"Discoverable": dbus.MakeVariant(a.Discoverable),
				"Discovering":  dbus.MakeVariant(a.Discovering),
			},
		}
		for _, d := range a.Devices {
			dp := fakeDevicePath(a.Name, d.Address)
			ifaces := map[string]map[string]dbus.Variant{
				fakeBluezDeviceIface: {
					"Adapter":   dbus.MakeVariant(ap),
					"Address":   dbus.MakeVariant(d.Address),
					"Name":      dbus.MakeVariant(d.Name),
					"Alias":     dbus.MakeVariant(d.Alias),
					"Icon":      dbus.MakeVariant(d.Icon),
					"Paired":    dbus.MakeVariant(d.Paired),
					"Trusted":   dbus.MakeVariant(d.Trusted),
					"Connected": dbus.MakeVariant(d.Connected),
				},
			}
			if d.Battery != nil {
				ifaces[fakeBluezBatteryIface] = map[string]dbus.Variant{
					"Percentage": dbus.MakeVariant(*d.Battery),
				}
			}
			objs[dp] = ifaces
		}
	}
	return objs, nil
}

type fakeAgentManager struct {
	bus *fakeBluezBus
}

func (m *fakeAgentManager) RegisterAgent(sender dbus.Sender, agent dbus.ObjectPath, _ string) *dbus.Error {
	m.bus.mu.Lock()
	m.bus.agentSender = sender
	m.bus.agentPath = agent
	m.bus.mu.Unlock()
	return nil
}

func (m *fakeAgentManager) UnregisterAgent(_ dbus.Sender, agent dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	if m.bus.agentPath == agent {
		m.bus.agentSender = ""
		m.bus.agentPath = ""
	}
	m.bus.mu.Unlock()
	return nil
}

type fakeAdapterObj struct {
	bus  *fakeBluezBus
	name string
}

func (o *fakeAdapterObj) StartDiscovery() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"adapter not found"})
	}
	a.Discovering = true
	return nil
}

func (o *fakeAdapterObj) StopDiscovery() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"adapter not found"})
	}
	if !a.Discovering {
		return dbus.NewError("org.bluez.Error.Failed", []any{"No discovery started"})
	}
	a.Discovering = false
	o.bus.stopDiscoveryCount[o.name]++
	return nil
}

func (o *fakeAdapterObj) RemoveDevice(device dbus.ObjectPath) *dbus.Error {
	o.bus.mu.Lock()
	a, ok := o.bus.adapters[o.name]
	if !ok {
		o.bus.mu.Unlock()
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"adapter not found"})
	}
	removedAddr := ""
	for i, d := range a.Devices {
		if fakeDevicePath(o.name, d.Address) == device {
			removedAddr = d.Address
			a.Devices = append(a.Devices[:i], a.Devices[i+1:]...)
			break
		}
	}
	o.bus.mu.Unlock()

	if removedAddr == "" {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"device not found"})
	}
	o.bus.unexportDevice(o.name, removedAddr)
	return nil
}

type fakeAdapterProps struct {
	bus  *fakeBluezBus
	name string
}

func (p *fakeAdapterProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != fakeBluezAdapterIface {
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	a, ok := p.bus.adapters[p.name]
	if !ok {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"adapter not found"})
	}
	b, ok := val.Value().(bool)
	if !ok {
		return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected bool"})
	}
	switch prop {
	case "Powered":
		a.Powered = b
	case "Pairable":
		a.Pairable = b
	case "Discoverable":
		a.Discoverable = b
	default:
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return nil
}

type fakeDeviceObj struct {
	bus     *fakeBluezBus
	adapter string
	addr    string
}

func (o *fakeDeviceObj) Connect() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	_, d, _ := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"device not found"})
	}
	d.Connected = true
	return nil
}

func (o *fakeDeviceObj) Disconnect() *dbus.Error {
	o.bus.mu.Lock()
	defer o.bus.mu.Unlock()
	_, d, _ := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"device not found"})
	}
	d.Connected = false
	return nil
}

func (o *fakeDeviceObj) Pair() *dbus.Error {
	o.bus.mu.Lock()
	_, d, _ := o.bus.findDeviceLocked(o.adapter, o.addr)
	if d == nil {
		o.bus.mu.Unlock()
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"device not found"})
	}
	mode := d.PairMode
	passkey := d.PairPasskey
	pin := d.PairPin
	agentSender := o.bus.agentSender
	agentPath := o.bus.agentPath
	o.bus.mu.Unlock()

	if mode != pairImmediate {
		if agentSender == "" || agentPath == "" {
			return dbus.NewError("org.bluez.Error.AuthenticationFailed", []any{"no agent registered"})
		}
		devPath := fakeDevicePath(o.adapter, o.addr)
		agentObj := o.bus.conn.Object(string(agentSender), agentPath)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		switch mode {
		case pairConfirmPasskey:
			if err := agentObj.CallWithContext(ctx, fakeBluezAgentIface+".RequestConfirmation", 0, devPath, passkey).Err; err != nil {
				return toDBusError(err)
			}
		case pairEnterPin:
			var got string
			if err := agentObj.CallWithContext(ctx, fakeBluezAgentIface+".RequestPinCode", 0, devPath).Store(&got); err != nil {
				return toDBusError(err)
			}
			if got != pin {
				return dbus.NewError("org.bluez.Error.AuthenticationFailed", []any{fmt.Sprintf("wrong pin %q", got)})
			}
		case pairEnterPasskey:
			var got uint32
			if err := agentObj.CallWithContext(ctx, fakeBluezAgentIface+".RequestPasskey", 0, devPath).Store(&got); err != nil {
				return toDBusError(err)
			}
			if got != passkey {
				return dbus.NewError("org.bluez.Error.AuthenticationFailed", []any{fmt.Sprintf("wrong passkey %d", got)})
			}
		case pairDisplayPin:
			if err := agentObj.CallWithContext(ctx, fakeBluezAgentIface+".DisplayPinCode", 0, devPath, pin).Err; err != nil {
				return toDBusError(err)
			}
		case pairDisplayPasskey:
			if err := agentObj.CallWithContext(ctx, fakeBluezAgentIface+".DisplayPasskey", 0, devPath, passkey, uint16(0)).Err; err != nil {
				return toDBusError(err)
			}
		}
	}

	o.bus.mu.Lock()
	if _, d, _ := o.bus.findDeviceLocked(o.adapter, o.addr); d != nil {
		d.Paired = true
	}
	o.bus.mu.Unlock()
	return nil
}

func toDBusError(err error) *dbus.Error {
	if de, ok := errors.AsType[dbus.Error](err); ok {
		return &de
	}
	return dbus.NewError("org.bluez.Error.Failed", []any{err.Error()})
}

type fakeDeviceProps struct {
	bus     *fakeBluezBus
	adapter string
	addr    string
}

func (p *fakeDeviceProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != fakeBluezDeviceIface {
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	_, d, _ := p.bus.findDeviceLocked(p.adapter, p.addr)
	if d == nil {
		return dbus.NewError("org.bluez.Error.DoesNotExist", []any{"device not found"})
	}
	switch prop {
	case "Trusted":
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected bool"})
		}
		d.Trusted = b
	case "Alias":
		s, ok := val.Value().(string)
		if !ok {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected string"})
		}
		d.Alias = s
	default:
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return nil
}
