//go:build e2e

package e2e

import (
	"context"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	fakeIWDBusName         = "net.connman.iwd"
	fakeIWDObjectManager   = "org.freedesktop.DBus.ObjectManager"
	fakeIWDPropertiesIface = "org.freedesktop.DBus.Properties"
	fakeIWDAdapterIface    = "net.connman.iwd.Adapter"
	fakeIWDDeviceIface     = "net.connman.iwd.Device"
	fakeIWDStationIface    = "net.connman.iwd.Station"
	fakeIWDStationDiag     = "net.connman.iwd.StationDiagnostic"
	fakeIWDNetworkIface    = "net.connman.iwd.Network"
	fakeIWDKnownIface      = "net.connman.iwd.KnownNetwork"
	fakeIWDAPIface         = "net.connman.iwd.AccessPoint"
	fakeIWDAPDiag          = "net.connman.iwd.AccessPointDiagnostic"
	fakeIWDAgentMgrIface   = "net.connman.iwd.AgentManager"
	fakeIWDAgentIface      = "net.connman.iwd.Agent"
)

type fakeIWDOrderedNet struct {
	Path   dbus.ObjectPath
	Signal int16
}

type fakeIWDHiddenAP struct {
	Address string
	Signal  int16
	Type    string
}

type fakeIWDNetwork struct {
	Path        dbus.ObjectPath
	Name        string
	Type        string
	Signal      int16
	Connected   bool
	KnownPath   dbus.ObjectPath
	RequirePass string // if non-empty and not known, invoke Agent.RequestPassphrase
}

type fakeIWDKnownNetwork struct {
	Path        dbus.ObjectPath
	Name        string
	Type        string
	Hidden      bool
	AutoConnect bool
	Forgotten   bool
}

type fakeIWDBus struct {
	t    *testing.T
	addr string
	conn *dbus.Conn

	mu sync.Mutex

	adapterPath dbus.ObjectPath
	devicePath  dbus.ObjectPath
	deviceName  string
	deviceAddr  string
	powered     bool
	mode        string // "station" or "ap"

	stationState  string
	scanning      bool
	connectedPath dbus.ObjectPath
	diagFreqMHz   uint32
	diagSecurity  string
	diagBSS       string

	apStarted bool
	apName    string
	apFreqMHz uint32
	apCipher  string
	apClients []string

	networks     map[dbus.ObjectPath]*fakeIWDNetwork
	knownNets    map[dbus.ObjectPath]*fakeIWDKnownNetwork
	hiddenAPs    []fakeIWDHiddenAP
	lastHidden   string
	scanCount    int
	agentSender  dbus.Sender
	agentPath    dbus.ObjectPath
	agentDropped bool
}

func startFakeIWD(t *testing.T) *fakeIWDBus {
	t.Helper()
	return startFakeIWDOnAddr(t, startPrivateDBus(t))
}

func startFakeIWDOnAddr(t *testing.T, addr string) *fakeIWDBus {
	t.Helper()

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

	reply, err := conn.RequestName(fakeIWDBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("request name %s: %v", fakeIWDBusName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		t.Fatalf("request name %s got reply %d, want primary owner", fakeIWDBusName, reply)
	}

	homePath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte("HomeNet")) + "_psk")
	homeKnown := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte("HomeNet")) + "_psk")
	oldKnown := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte("OldNet")) + "_psk")
	guestPath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte("GuestPSK")) + "_psk")
	corpPath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte("CorpEAP")) + "_8021x")

	b := &fakeIWDBus{
		t:             t,
		addr:          addr,
		conn:          conn,
		adapterPath:   "/net/connman/iwd/0",
		devicePath:    "/net/connman/iwd/0/1",
		deviceName:    "wlan0",
		deviceAddr:    "AA:BB:CC:DD:EE:11",
		powered:       true,
		mode:          "station",
		stationState:  "connected",
		connectedPath: homePath,
		diagFreqMHz:   5180,
		diagSecurity:  "WPA2-Personal",
		diagBSS:       "00:11:22:33:44:55",
		apFreqMHz:     2437,
		apCipher:      "CCMP",
		apClients:     []string{"12:34:56:78:9A:BC"},
		networks: map[dbus.ObjectPath]*fakeIWDNetwork{
			homePath: {
				Path:      homePath,
				Name:      "HomeNet",
				Type:      "psk",
				Signal:    -5200,
				Connected: true,
				KnownPath: homeKnown,
			},
			guestPath: {
				Path:        guestPath,
				Name:        "GuestPSK",
				Type:        "psk",
				Signal:      -6500,
				RequirePass: "guestpass",
			},
			corpPath: {
				Path:   corpPath,
				Name:   "CorpEAP",
				Type:   "8021x",
				Signal: -7000,
			},
		},
		knownNets: map[dbus.ObjectPath]*fakeIWDKnownNetwork{
			homeKnown: {
				Path:        homeKnown,
				Name:        "HomeNet",
				Type:        "psk",
				Hidden:      false,
				AutoConnect: true,
			},
			oldKnown: {
				Path:        oldKnown,
				Name:        "OldNet",
				Type:        "psk",
				Hidden:      false,
				AutoConnect: false,
			},
		},
		hiddenAPs: []fakeIWDHiddenAP{
			{Address: "11:22:33:44:55:66", Signal: -7700, Type: "psk"},
		},
	}

	t.Cleanup(func() {
		_ = conn.Close()
	})

	if err := conn.Export(&fakeIWDObjectMgr{bus: b}, dbus.ObjectPath("/"), fakeIWDObjectManager); err != nil {
		t.Fatalf("export ObjectManager: %v", err)
	}
	if err := conn.Export(&fakeIWDAgentMgr{bus: b}, dbus.ObjectPath("/net/connman/iwd"), fakeIWDAgentMgrIface); err != nil {
		t.Fatalf("export AgentManager: %v", err)
	}

	// Device interfaces + Properties
	if err := conn.Export(&fakeIWDDeviceProps{bus: b}, b.devicePath, fakeIWDPropertiesIface); err != nil {
		t.Fatalf("export Device Properties: %v", err)
	}
	if err := conn.Export(&fakeIWDStationObj{bus: b}, b.devicePath, fakeIWDStationIface); err != nil {
		t.Fatalf("export Station: %v", err)
	}
	if err := conn.Export(&fakeIWDStationDiagObj{bus: b}, b.devicePath, fakeIWDStationDiag); err != nil {
		t.Fatalf("export StationDiagnostic: %v", err)
	}
	if err := conn.Export(&fakeIWDAPObj{bus: b}, b.devicePath, fakeIWDAPIface); err != nil {
		t.Fatalf("export AccessPoint: %v", err)
	}
	if err := conn.Export(&fakeIWDAPDiagObj{bus: b}, b.devicePath, fakeIWDAPDiag); err != nil {
		t.Fatalf("export AccessPointDiagnostic: %v", err)
	}

	for p := range b.networks {
		b.exportNetwork(p)
	}
	for p := range b.knownNets {
		b.exportKnownNetwork(p)
	}

	return b
}

func (b *fakeIWDBus) exportNetwork(p dbus.ObjectPath) {
	if err := b.conn.Export(&fakeIWDNetworkObj{bus: b, path: p}, p, fakeIWDNetworkIface); err != nil {
		b.t.Fatalf("export Network %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeIWDNetworkProps{bus: b, path: p}, p, fakeIWDPropertiesIface); err != nil {
		b.t.Fatalf("export Network Properties %s: %v", p, err)
	}
}

func (b *fakeIWDBus) exportKnownNetwork(p dbus.ObjectPath) {
	if err := b.conn.Export(&fakeIWDKnownObj{bus: b, path: p}, p, fakeIWDKnownIface); err != nil {
		b.t.Fatalf("export KnownNetwork %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeIWDKnownProps{bus: b, path: p}, p, fakeIWDPropertiesIface); err != nil {
		b.t.Fatalf("export KnownNetwork Properties %s: %v", p, err)
	}
}

func (b *fakeIWDBus) EnvOption() envOption {
	return withEnv("DBUS_SYSTEM_BUS_ADDRESS", b.addr)
}

func (b *fakeIWDBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentPath != ""
}

func (b *fakeIWDBus) Known(name string) (fakeIWDKnownNetwork, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, kn := range b.knownNets {
		if kn.Name == name && !kn.Forgotten {
			return *kn, true
		}
	}
	return fakeIWDKnownNetwork{}, false
}

func (b *fakeIWDBus) ConnectedName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n, ok := b.networks[b.connectedPath]; ok {
		return n.Name
	}
	return ""
}

func (b *fakeIWDBus) Mode() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mode
}

func (b *fakeIWDBus) Powered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.powered
}

func (b *fakeIWDBus) SetPowered(powered bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.powered = powered
}

func (b *fakeIWDBus) APStarted() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.apStarted, b.apName
}

func (b *fakeIWDBus) ScanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scanCount
}

func (b *fakeIWDBus) LastHidden() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastHidden
}

type fakeIWDObjectMgr struct{ bus *fakeIWDBus }

func (m *fakeIWDObjectMgr) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	b := m.bus
	b.mu.Lock()
	defer b.mu.Unlock()

	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		b.adapterPath: {
			fakeIWDAdapterIface: {
				"Name":           dbus.MakeVariant("phy0"),
				"Model":          dbus.MakeVariant("AX210-E2E"),
				"Vendor":         dbus.MakeVariant("Intel-E2E"),
				"SupportedModes": dbus.MakeVariant([]string{"station", "ap"}),
				"Powered":        dbus.MakeVariant(b.powered),
			},
		},
	}

	devIfaces := map[string]map[string]dbus.Variant{
		fakeIWDDeviceIface: {
			"Name":    dbus.MakeVariant(b.deviceName),
			"Address": dbus.MakeVariant(b.deviceAddr),
			"Adapter": dbus.MakeVariant(b.adapterPath),
			"Mode":    dbus.MakeVariant(b.mode),
			"Powered": dbus.MakeVariant(b.powered),
		},
	}

	if b.mode == "station" {
		stProps := map[string]dbus.Variant{
			"State":    dbus.MakeVariant(b.stationState),
			"Scanning": dbus.MakeVariant(b.scanning),
		}
		if b.connectedPath != "" {
			stProps["ConnectedNetwork"] = dbus.MakeVariant(b.connectedPath)
		}
		devIfaces[fakeIWDStationIface] = stProps
		devIfaces[fakeIWDStationDiag] = map[string]dbus.Variant{}
	} else {
		devIfaces[fakeIWDAPIface] = map[string]dbus.Variant{
			"Started":         dbus.MakeVariant(b.apStarted),
			"Name":            dbus.MakeVariant(b.apName),
			"Frequency":       dbus.MakeVariant(b.apFreqMHz),
			"Scanning":        dbus.MakeVariant(b.scanning),
			"GroupCipher":     dbus.MakeVariant(b.apCipher),
			"PairwiseCiphers": dbus.MakeVariant([]string{"CCMP"}),
		}
		devIfaces[fakeIWDAPDiag] = map[string]dbus.Variant{}
	}
	objs[b.devicePath] = devIfaces

	for p, kn := range b.knownNets {
		if kn.Forgotten {
			continue
		}
		objs[p] = map[string]map[string]dbus.Variant{
			fakeIWDKnownIface: {
				"Name":        dbus.MakeVariant(kn.Name),
				"Type":        dbus.MakeVariant(kn.Type),
				"Hidden":      dbus.MakeVariant(kn.Hidden),
				"AutoConnect": dbus.MakeVariant(kn.AutoConnect),
			},
		}
	}

	for p, n := range b.networks {
		props := map[string]dbus.Variant{
			"Name":      dbus.MakeVariant(n.Name),
			"Type":      dbus.MakeVariant(n.Type),
			"Connected": dbus.MakeVariant(n.Connected),
		}
		if n.KnownPath != "" {
			if kn, ok := b.knownNets[n.KnownPath]; ok && !kn.Forgotten {
				props["KnownNetwork"] = dbus.MakeVariant(n.KnownPath)
			}
		}
		objs[p] = map[string]map[string]dbus.Variant{
			fakeIWDNetworkIface: props,
		}
	}

	return objs, nil
}

type fakeIWDAgentMgr struct{ bus *fakeIWDBus }

func (m *fakeIWDAgentMgr) RegisterAgent(sender dbus.Sender, agentPath dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = sender
	m.bus.agentPath = agentPath
	return nil
}

func (m *fakeIWDAgentMgr) UnregisterAgent(_ dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = ""
	m.bus.agentPath = ""
	m.bus.agentDropped = true
	return nil
}

type fakeIWDDeviceProps struct{ bus *fakeIWDBus }

func (p *fakeIWDDeviceProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != fakeIWDDeviceIface {
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case "Powered":
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected bool"})
		}
		p.bus.powered = b
	case "Mode":
		s, ok := val.Value().(string)
		if !ok || (s != "station" && s != "ap") {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected station or ap"})
		}
		p.bus.mode = s
		p.bus.scanning = false
	default:
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return nil
}

type fakeIWDStationObj struct{ bus *fakeIWDBus }

func (s *fakeIWDStationObj) Scan() *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.scanning = true
	s.bus.scanCount++
	return nil
}

func (s *fakeIWDStationObj) Disconnect() *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if s.bus.connectedPath != "" {
		if n, ok := s.bus.networks[s.bus.connectedPath]; ok {
			n.Connected = false
		}
	}
	s.bus.connectedPath = ""
	s.bus.stationState = "disconnected"
	return nil
}

func (s *fakeIWDStationObj) GetOrderedNetworks() ([]fakeIWDOrderedNet, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	out := make([]fakeIWDOrderedNet, 0, len(s.bus.networks))
	for _, n := range s.bus.networks {
		out = append(out, fakeIWDOrderedNet{Path: n.Path, Signal: n.Signal})
	}
	// Stable ordering: connected/strongest first (HomeNet, GuestPSK, CorpEAP).
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Signal > out[i].Signal {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (s *fakeIWDStationObj) GetHiddenAccessPoints() ([]fakeIWDHiddenAP, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	out := make([]fakeIWDHiddenAP, len(s.bus.hiddenAPs))
	copy(out, s.bus.hiddenAPs)
	return out, nil
}

func (s *fakeIWDStationObj) ConnectHiddenNetwork(ssid string) *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.lastHidden = ssid
	return nil
}

type fakeIWDStationDiagObj struct{ bus *fakeIWDBus }

func (d *fakeIWDStationDiagObj) GetDiagnostics() (map[string]dbus.Variant, *dbus.Error) {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	return map[string]dbus.Variant{
		"ConnectedBss": dbus.MakeVariant(d.bus.diagBSS),
		"Frequency":    dbus.MakeVariant(d.bus.diagFreqMHz),
		"Channel":      dbus.MakeVariant(uint16(36)),
		"Security":     dbus.MakeVariant(d.bus.diagSecurity),
		"RSSI":         dbus.MakeVariant(int16(-52)),
	}, nil
}

type fakeIWDNetworkProps struct {
	bus  *fakeIWDBus
	path dbus.ObjectPath
}

func (p *fakeIWDNetworkProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != fakeIWDNetworkIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	n, ok := p.bus.networks[p.path]
	if !ok {
		return dbus.Variant{}, dbus.NewError("net.connman.iwd.NotFound", []any{"network not found"})
	}
	if prop == "Name" {
		return dbus.MakeVariant(n.Name), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
}

type fakeIWDNetworkObj struct {
	bus  *fakeIWDBus
	path dbus.ObjectPath
}

func (o *fakeIWDNetworkObj) Connect() *dbus.Error {
	o.bus.mu.Lock()
	n, ok := o.bus.networks[o.path]
	if !ok {
		o.bus.mu.Unlock()
		return dbus.NewError("net.connman.iwd.NotFound", []any{"network not found"})
	}
	needPass := n.RequirePass
	isKnown := n.KnownPath != ""
	agentSender := o.bus.agentSender
	agentPath := o.bus.agentPath
	netName := n.Name
	netType := n.Type
	o.bus.mu.Unlock()

	if !isKnown && needPass != "" {
		if agentSender == "" || agentPath == "" {
			return dbus.NewError("net.connman.iwd.NoAgent", []any{"no agent"})
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var got string
		err := o.bus.conn.Object(string(agentSender), agentPath).CallWithContext(
			ctx, fakeIWDAgentIface+".RequestPassphrase", 0, o.path,
		).Store(&got)
		if err != nil {
			return toDBusError(err)
		}
		if got != needPass {
			return dbus.NewError("net.connman.iwd.Failed", []any{fmt.Sprintf("wrong passphrase %q", got)})
		}
	}

	o.bus.mu.Lock()
	if o.bus.connectedPath != "" {
		if prev, ok := o.bus.networks[o.bus.connectedPath]; ok {
			prev.Connected = false
		}
	}
	n.Connected = true
	o.bus.connectedPath = o.path
	o.bus.stationState = "connected"
	if n.KnownPath == "" {
		kp := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte(netName)) + "_" + netType)
		n.KnownPath = kp
		o.bus.knownNets[kp] = &fakeIWDKnownNetwork{
			Path:        kp,
			Name:        netName,
			Type:        netType,
			AutoConnect: true,
		}
		o.bus.exportKnownNetwork(kp)
	}
	o.bus.mu.Unlock()
	return nil
}

type fakeIWDKnownObj struct {
	bus  *fakeIWDBus
	path dbus.ObjectPath
}

func (k *fakeIWDKnownObj) Forget() *dbus.Error {
	k.bus.mu.Lock()
	defer k.bus.mu.Unlock()
	kn, ok := k.bus.knownNets[k.path]
	if !ok {
		return dbus.NewError("net.connman.iwd.NotFound", []any{"known network not found"})
	}
	kn.Forgotten = true
	for _, n := range k.bus.networks {
		if n.KnownPath == k.path {
			n.KnownPath = ""
			if n.Connected {
				n.Connected = false
				k.bus.connectedPath = ""
				k.bus.stationState = "disconnected"
			}
		}
	}
	return nil
}

type fakeIWDKnownProps struct {
	bus  *fakeIWDBus
	path dbus.ObjectPath
}

func (p *fakeIWDKnownProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != fakeIWDKnownIface {
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	kn, ok := p.bus.knownNets[p.path]
	if !ok || kn.Forgotten {
		return dbus.NewError("net.connman.iwd.NotFound", []any{"known network not found"})
	}
	if prop == "AutoConnect" {
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected bool"})
		}
		kn.AutoConnect = b
		return nil
	}
	return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
}

type fakeIWDAPObj struct{ bus *fakeIWDBus }

func (a *fakeIWDAPObj) Start(ssid, _ string) *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.apStarted = true
	a.bus.apName = ssid
	return nil
}

func (a *fakeIWDAPObj) Stop() *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.apStarted = false
	a.bus.apName = ""
	return nil
}

func (a *fakeIWDAPObj) Scan() *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.scanning = true
	a.bus.scanCount++
	return nil
}

type fakeIWDAPDiagObj struct{ bus *fakeIWDBus }

func (d *fakeIWDAPDiagObj) GetDiagnostics() ([]map[string]dbus.Variant, *dbus.Error) {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	out := make([]map[string]dbus.Variant, 0, len(d.bus.apClients))
	for _, mac := range d.bus.apClients {
		out = append(out, map[string]dbus.Variant{
			"Address": dbus.MakeVariant(mac),
		})
	}
	return out, nil
}
