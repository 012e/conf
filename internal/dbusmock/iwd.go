package dbusmock

import (
	"context"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"conf/internal/dbusx"

	"github.com/godbus/dbus/v5"
)

const (
	iwdBusName       = "net.connman.iwd"
	iwdAdapterIface  = "net.connman.iwd.Adapter"
	iwdDeviceIface   = "net.connman.iwd.Device"
	iwdStationIface  = "net.connman.iwd.Station"
	iwdStationDiag   = "net.connman.iwd.StationDiagnostic"
	iwdNetworkIface  = "net.connman.iwd.Network"
	iwdKnownIface    = "net.connman.iwd.KnownNetwork"
	iwdAPIface       = "net.connman.iwd.AccessPoint"
	iwdAPDiag        = "net.connman.iwd.AccessPointDiagnostic"
	iwdAgentMgrIface = "net.connman.iwd.AgentManager"
	iwdAgentIface    = "net.connman.iwd.Agent"

	iwdStateConnected    = "connected"
	iwdStateDisconnected = "disconnected"

	errIWDNotFound      = "net.connman.iwd.NotFound"
	msgKnownNetNotFound = "known network not found"
)

type iwdOrderedNet struct {
	Path   dbus.ObjectPath
	Signal int16
}

type iwdHiddenAP struct {
	Address string
	Signal  int16
	Type    string
}

type iwdNetwork struct {
	Path        dbus.ObjectPath
	Name        string
	Type        string
	Signal      int16
	Connected   bool
	KnownPath   dbus.ObjectPath
	RequirePass string // if non-empty and not known, invoke Agent.RequestPassphrase
}

// IWDKnownNetwork is a snapshot of a known network in IWDBus.
type IWDKnownNetwork struct {
	Path        dbus.ObjectPath
	Name        string
	Type        string
	Hidden      bool
	AutoConnect bool
	Forgotten   bool
}

// IWDBus hosts a mock net.connman.iwd service over D-Bus.
type IWDBus struct {
	t    testing.TB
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

	networks     map[dbus.ObjectPath]*iwdNetwork
	knownNets    map[dbus.ObjectPath]*IWDKnownNetwork
	hiddenAPs    []iwdHiddenAP
	lastHidden   string
	scanCount    int
	agentSender  dbus.Sender
	agentPath    dbus.ObjectPath
	agentDropped bool
}

// StartIWD starts a private dbus-daemon and exports a mock net.connman.iwd service.
func StartIWD(tb testing.TB) *IWDBus {
	tb.Helper()
	return StartIWDOnAddr(tb, StartPrivateBus(tb))
}

// StartIWDOnAddr exports a mock net.connman.iwd service on an existing bus address.
func StartIWDOnAddr(tb testing.TB, addr string) *IWDBus {
	tb.Helper()
	conn := DialAndOwn(tb, addr, iwdBusName)

	homePath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte(netNameHome)) + "_psk")
	homeKnown := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte(netNameHome)) + "_psk")
	oldKnown := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte(netNameOld)) + "_psk")
	guestPath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte(netNamePSK)) + "_psk")
	corpPath := dbus.ObjectPath("/net/connman/iwd/0/1/" + hex.EncodeToString([]byte(netNameEAP)) + "_8021x")

	b := &IWDBus{
		t:             tb,
		addr:          addr,
		conn:          conn,
		adapterPath:   "/net/connman/iwd/0",
		devicePath:    "/net/connman/iwd/0/1",
		deviceName:    defaultDeviceName,
		deviceAddr:    defaultDeviceMAC,
		powered:       true,
		mode:          modeStation,
		stationState:  iwdStateConnected,
		connectedPath: homePath,
		diagFreqMHz:   5180,
		diagSecurity:  "WPA2-Personal",
		diagBSS:       "00:11:22:33:44:55",
		apFreqMHz:     2437,
		apCipher:      "CCMP",
		apClients:     []string{"12:34:56:78:9A:BC"},
		networks: map[dbus.ObjectPath]*iwdNetwork{
			homePath: {
				Path:      homePath,
				Name:      netNameHome,
				Type:      netTypePSK,
				Signal:    -5200,
				Connected: true,
				KnownPath: homeKnown,
			},
			guestPath: {
				Path:        guestPath,
				Name:        netNamePSK,
				Type:        netTypePSK,
				Signal:      -6500,
				RequirePass: "guestpass",
			},
			corpPath: {
				Path:   corpPath,
				Name:   netNameEAP,
				Type:   "8021x",
				Signal: -7000,
			},
		},
		knownNets: map[dbus.ObjectPath]*IWDKnownNetwork{
			homeKnown: {
				Path:        homeKnown,
				Name:        netNameHome,
				Type:        netTypePSK,
				Hidden:      false,
				AutoConnect: true,
			},
			oldKnown: {
				Path:        oldKnown,
				Name:        netNameOld,
				Type:        netTypePSK,
				Hidden:      false,
				AutoConnect: false,
			},
		},
		hiddenAPs: []iwdHiddenAP{
			{Address: "11:22:33:44:55:66", Signal: -7700, Type: netTypePSK},
		},
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if err := conn.Export(&iwdObjectMgr{bus: b}, dbus.ObjectPath("/"), dbusx.ObjectManagerIface); err != nil {
		tb.Fatalf("export ObjectManager: %v", err)
	}
	if err := conn.Export(&iwdAgentMgr{bus: b}, dbus.ObjectPath("/net/connman/iwd"), iwdAgentMgrIface); err != nil {
		tb.Fatalf("export AgentManager: %v", err)
	}

	// Device interfaces + Properties
	if err := conn.Export(&iwdDeviceProps{bus: b}, b.devicePath, dbusx.PropertiesIface); err != nil {
		tb.Fatalf("export Device Properties: %v", err)
	}
	if err := conn.Export(&iwdStationObj{bus: b}, b.devicePath, iwdStationIface); err != nil {
		tb.Fatalf("export Station: %v", err)
	}
	if err := conn.Export(&iwdStationDiagObj{bus: b}, b.devicePath, iwdStationDiag); err != nil {
		tb.Fatalf("export StationDiagnostic: %v", err)
	}
	if err := conn.Export(&iwdAPObj{bus: b}, b.devicePath, iwdAPIface); err != nil {
		tb.Fatalf("export AccessPoint: %v", err)
	}
	if err := conn.Export(&iwdAPDiagObj{bus: b}, b.devicePath, iwdAPDiag); err != nil {
		tb.Fatalf("export AccessPointDiagnostic: %v", err)
	}

	for p := range b.networks {
		b.exportNetwork(p)
	}
	for p := range b.knownNets {
		b.exportKnownNetwork(p)
	}

	return b
}

func (b *IWDBus) exportNetwork(p dbus.ObjectPath) {
	if err := b.conn.Export(&iwdNetworkObj{bus: b, path: p}, p, iwdNetworkIface); err != nil {
		b.t.Fatalf("export Network %s: %v", p, err)
	}
	if err := b.conn.Export(&iwdNetworkProps{bus: b, path: p}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export Network Properties %s: %v", p, err)
	}
}

func (b *IWDBus) exportKnownNetwork(p dbus.ObjectPath) {
	if err := b.conn.Export(&iwdKnownObj{bus: b, path: p}, p, iwdKnownIface); err != nil {
		b.t.Fatalf("export KnownNetwork %s: %v", p, err)
	}
	if err := b.conn.Export(&iwdKnownProps{bus: b, path: p}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export KnownNetwork Properties %s: %v", p, err)
	}
}

// Addr returns the D-Bus address hosting this mock service.
func (b *IWDBus) Addr() string {
	return b.addr
}

// AgentRegistered reports whether an iwd agent is currently registered.
func (b *IWDBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentPath != ""
}

// Known returns a snapshot of the named known network if present and not forgotten.
func (b *IWDBus) Known(name string) (IWDKnownNetwork, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, kn := range b.knownNets {
		if kn.Name == name && !kn.Forgotten {
			return *kn, true
		}
	}
	return IWDKnownNetwork{}, false
}

// ConnectedName returns the SSID of the currently connected network, or "".
func (b *IWDBus) ConnectedName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n, ok := b.networks[b.connectedPath]; ok {
		return n.Name
	}
	return ""
}

// Mode returns the current device mode ("station" or "ap").
func (b *IWDBus) Mode() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mode
}

// Powered reports whether the mock device is powered on.
func (b *IWDBus) Powered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.powered
}

// SetPowered sets the mock device power state.
func (b *IWDBus) SetPowered(powered bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.powered = powered
}

// APStarted reports whether the mock access point is active and its SSID.
func (b *IWDBus) APStarted() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.apStarted, b.apName
}

// ScanCount returns the number of Scan calls received.
func (b *IWDBus) ScanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scanCount
}

// LastHidden returns the most recent SSID passed to ConnectHiddenNetwork.
func (b *IWDBus) LastHidden() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastHidden
}

// EmitStationPropertiesChanged emits PropertiesChanged for net.connman.iwd.Station
// on the mock device object path.
func (b *IWDBus) EmitStationPropertiesChanged(changed map[string]dbus.Variant) error {
	return b.conn.Emit(
		b.devicePath,
		dbusx.PropertiesIface+"."+dbusx.PropertiesChangedMember,
		iwdStationIface,
		changed,
		[]string{},
	)
}

type iwdObjectMgr struct{ bus *IWDBus }

func (m *iwdObjectMgr) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	b := m.bus
	b.mu.Lock()
	defer b.mu.Unlock()

	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		b.adapterPath: {
			iwdAdapterIface: {
				propName:         dbus.MakeVariant("phy0"),
				"Model":          dbus.MakeVariant("AX210-E2E"),
				"Vendor":         dbus.MakeVariant("Intel-E2E"),
				"SupportedModes": dbus.MakeVariant([]string{modeStation, modeAP}),
				propPowered:      dbus.MakeVariant(b.powered),
			},
		},
	}

	devIfaces := map[string]map[string]dbus.Variant{
		iwdDeviceIface: {
			propName:    dbus.MakeVariant(b.deviceName),
			propAddress: dbus.MakeVariant(b.deviceAddr),
			"Adapter":   dbus.MakeVariant(b.adapterPath),
			propMode:    dbus.MakeVariant(b.mode),
			propPowered: dbus.MakeVariant(b.powered),
		},
	}

	if b.mode == modeStation {
		stProps := map[string]dbus.Variant{
			propState:  dbus.MakeVariant(b.stationState),
			"Scanning": dbus.MakeVariant(b.scanning),
		}
		if b.connectedPath != "" {
			stProps["ConnectedNetwork"] = dbus.MakeVariant(b.connectedPath)
		}
		devIfaces[iwdStationIface] = stProps
		devIfaces[iwdStationDiag] = map[string]dbus.Variant{}
	} else {
		devIfaces[iwdAPIface] = map[string]dbus.Variant{
			"Started":         dbus.MakeVariant(b.apStarted),
			propName:          dbus.MakeVariant(b.apName),
			propFrequency:     dbus.MakeVariant(b.apFreqMHz),
			"Scanning":        dbus.MakeVariant(b.scanning),
			"GroupCipher":     dbus.MakeVariant(b.apCipher),
			"PairwiseCiphers": dbus.MakeVariant([]string{"CCMP"}),
		}
		devIfaces[iwdAPDiag] = map[string]dbus.Variant{}
	}
	objs[b.devicePath] = devIfaces

	for p, kn := range b.knownNets {
		if kn.Forgotten {
			continue
		}
		objs[p] = map[string]map[string]dbus.Variant{
			iwdKnownIface: {
				propName:      dbus.MakeVariant(kn.Name),
				"Type":        dbus.MakeVariant(kn.Type),
				"Hidden":      dbus.MakeVariant(kn.Hidden),
				"AutoConnect": dbus.MakeVariant(kn.AutoConnect),
			},
		}
	}

	for p, n := range b.networks {
		props := map[string]dbus.Variant{
			propName:    dbus.MakeVariant(n.Name),
			"Type":      dbus.MakeVariant(n.Type),
			"Connected": dbus.MakeVariant(n.Connected),
		}
		if n.KnownPath != "" {
			if kn, ok := b.knownNets[n.KnownPath]; ok && !kn.Forgotten {
				props["KnownNetwork"] = dbus.MakeVariant(n.KnownPath)
			}
		}
		objs[p] = map[string]map[string]dbus.Variant{
			iwdNetworkIface: props,
		}
	}

	return objs, nil
}

type iwdAgentMgr struct{ bus *IWDBus }

func (m *iwdAgentMgr) RegisterAgent(sender dbus.Sender, agentPath dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = sender
	m.bus.agentPath = agentPath
	return nil
}

func (m *iwdAgentMgr) UnregisterAgent(_ dbus.ObjectPath) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = ""
	m.bus.agentPath = ""
	m.bus.agentDropped = true
	return nil
}

type iwdDeviceProps struct{ bus *IWDBus }

func (p *iwdDeviceProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != iwdDeviceIface {
		return dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case propPowered:
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError(errInvalidArgs, []any{msgExpectedBool})
		}
		p.bus.powered = b
	case propMode:
		s, ok := val.Value().(string)
		if !ok || (s != modeStation && s != modeAP) {
			return dbus.NewError(errInvalidArgs, []any{"expected station or ap"})
		}
		p.bus.mode = s
		p.bus.scanning = false
	default:
		return dbus.NewError(errUnknownProperty, []any{prop})
	}
	return nil
}

type iwdStationObj struct{ bus *IWDBus }

func (s *iwdStationObj) Scan() *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.scanning = true
	s.bus.scanCount++
	return nil
}

func (s *iwdStationObj) Disconnect() *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if s.bus.connectedPath != "" {
		if n, ok := s.bus.networks[s.bus.connectedPath]; ok {
			n.Connected = false
		}
	}
	s.bus.connectedPath = ""
	s.bus.stationState = iwdStateDisconnected
	return nil
}

func (s *iwdStationObj) GetOrderedNetworks() ([]iwdOrderedNet, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	out := make([]iwdOrderedNet, 0, len(s.bus.networks))
	for _, n := range s.bus.networks {
		out = append(out, iwdOrderedNet{Path: n.Path, Signal: n.Signal})
	}
	// Stable ordering: connected/strongest first (HomeNet, GuestPSK, CorpEAP).
	for i := range len(out) {
		for j := i + 1; j < len(out); j++ {
			if out[j].Signal > out[i].Signal {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (s *iwdStationObj) GetHiddenAccessPoints() ([]iwdHiddenAP, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	out := make([]iwdHiddenAP, len(s.bus.hiddenAPs))
	copy(out, s.bus.hiddenAPs)
	return out, nil
}

func (s *iwdStationObj) ConnectHiddenNetwork(ssid string) *dbus.Error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.lastHidden = ssid
	return nil
}

type iwdStationDiagObj struct{ bus *IWDBus }

func (d *iwdStationDiagObj) GetDiagnostics() (map[string]dbus.Variant, *dbus.Error) {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	return map[string]dbus.Variant{
		"ConnectedBss": dbus.MakeVariant(d.bus.diagBSS),
		propFrequency:  dbus.MakeVariant(d.bus.diagFreqMHz),
		"Channel":      dbus.MakeVariant(uint16(36)),
		"Security":     dbus.MakeVariant(d.bus.diagSecurity),
		"RSSI":         dbus.MakeVariant(int16(-52)),
	}, nil
}

type iwdNetworkProps struct {
	bus  *IWDBus
	path dbus.ObjectPath
}

func (p *iwdNetworkProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != iwdNetworkIface {
		return dbus.Variant{}, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	n, ok := p.bus.networks[p.path]
	if !ok {
		return dbus.Variant{}, dbus.NewError(errIWDNotFound, []any{"network not found"})
	}
	if prop == propName {
		return dbus.MakeVariant(n.Name), nil
	}
	return dbus.Variant{}, dbus.NewError(errUnknownProperty, []any{prop})
}

type iwdNetworkObj struct {
	bus  *IWDBus
	path dbus.ObjectPath
}

func (o *iwdNetworkObj) Connect() *dbus.Error {
	o.bus.mu.Lock()
	n, ok := o.bus.networks[o.path]
	if !ok {
		o.bus.mu.Unlock()
		return dbus.NewError(errIWDNotFound, []any{"network not found"})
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
			ctx, iwdAgentIface+".RequestPassphrase", 0, o.path,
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
	o.bus.stationState = iwdStateConnected
	if n.KnownPath == "" {
		kp := dbus.ObjectPath("/net/connman/iwd/" + hex.EncodeToString([]byte(netName)) + "_" + netType)
		n.KnownPath = kp
		o.bus.knownNets[kp] = &IWDKnownNetwork{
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

type iwdKnownObj struct {
	bus  *IWDBus
	path dbus.ObjectPath
}

func (k *iwdKnownObj) Forget() *dbus.Error {
	k.bus.mu.Lock()
	defer k.bus.mu.Unlock()
	kn, ok := k.bus.knownNets[k.path]
	if !ok {
		return dbus.NewError(errIWDNotFound, []any{msgKnownNetNotFound})
	}
	kn.Forgotten = true
	for _, n := range k.bus.networks {
		if n.KnownPath == k.path {
			n.KnownPath = ""
			if n.Connected {
				n.Connected = false
				k.bus.connectedPath = ""
				k.bus.stationState = iwdStateDisconnected
			}
		}
	}
	return nil
}

type iwdKnownProps struct {
	bus  *IWDBus
	path dbus.ObjectPath
}

func (p *iwdKnownProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != iwdKnownIface {
		return dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	kn, ok := p.bus.knownNets[p.path]
	if !ok || kn.Forgotten {
		return dbus.NewError(errIWDNotFound, []any{msgKnownNetNotFound})
	}
	if prop == "AutoConnect" {
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError(errInvalidArgs, []any{msgExpectedBool})
		}
		kn.AutoConnect = b
		return nil
	}
	return dbus.NewError(errUnknownProperty, []any{prop})
}

type iwdAPObj struct{ bus *IWDBus }

func (a *iwdAPObj) Start(ssid, _ string) *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.apStarted = true
	a.bus.apName = ssid
	return nil
}

func (a *iwdAPObj) Stop() *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.apStarted = false
	a.bus.apName = ""
	return nil
}

func (a *iwdAPObj) Scan() *dbus.Error {
	a.bus.mu.Lock()
	defer a.bus.mu.Unlock()
	a.bus.scanning = true
	a.bus.scanCount++
	return nil
}

type iwdAPDiagObj struct{ bus *IWDBus }

func (d *iwdAPDiagObj) GetDiagnostics() ([]map[string]dbus.Variant, *dbus.Error) {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	out := make([]map[string]dbus.Variant, 0, len(d.bus.apClients))
	for _, mac := range d.bus.apClients {
		out = append(out, map[string]dbus.Variant{
			propAddress: dbus.MakeVariant(mac),
		})
	}
	return out, nil
}
