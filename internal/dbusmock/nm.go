package dbusmock

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"conf/internal/dbusx"

	"github.com/godbus/dbus/v5"
)

const (
	nmBusName          = "org.freedesktop.NetworkManager"
	nmPath             = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	nmSettingsPath     = dbus.ObjectPath("/org/freedesktop/NetworkManager/Settings")
	nmAgentManagerPath = dbus.ObjectPath("/org/freedesktop/NetworkManager/AgentManager")
	nmDevicePath       = dbus.ObjectPath("/org/freedesktop/NetworkManager/Devices/1")
	nmSecretAgentPath  = dbus.ObjectPath("/org/freedesktop/NetworkManager/SecretAgent")

	nmRootIface        = "org.freedesktop.NetworkManager"
	nmSettingsIface    = "org.freedesktop.NetworkManager.Settings"
	nmConnectionIface  = "org.freedesktop.NetworkManager.Settings.Connection"
	nmAgentMgrIface    = "org.freedesktop.NetworkManager.AgentManager"
	nmSecretAgentIface = "org.freedesktop.NetworkManager.SecretAgent"
	nmDeviceIface      = "org.freedesktop.NetworkManager.Device"
	nmWirelessIface    = "org.freedesktop.NetworkManager.Device.Wireless"
	nmAPIface          = "org.freedesktop.NetworkManager.AccessPoint"
	nmActiveConnIface  = "org.freedesktop.NetworkManager.Connection.Active"

	nmDeviceStateDisconnected uint32 = 30
	nmDeviceStateActivated    uint32 = 100
	nmDeviceTypeWiFi          uint32 = 2
	nmModeInfra               uint32 = 2
	nmModeAP                  uint32 = 3
	nmWirelessCapAP           uint32 = 0x40
	nmActiveStateActivated    uint32 = 2
	nmActiveStateDeactivated  uint32 = 4

	nmSecConnection = "connection"
	nmSecWireless   = "802-11-wireless"
	nmSecSecurity   = "802-11-wireless-security"
	nmSecEAP        = "802-1x"

	nmPropWirelessEnabled   = "WirelessEnabled"
	nmPropWirelessHWEnabled = "WirelessHardwareEnabled"
	nmPropAutoConnect       = "autoconnect"
	nmPropMode              = "mode"
	nmPropPSK               = "psk"
	nmPropSSID              = "ssid"
	nmModeStrInfra          = "infrastructure"

	errNMConnNotFound = "org.freedesktop.NetworkManager.Settings.ConnectionNotFound"
	msgConnNotFound   = "connection not found"
)

type nmAP struct {
	path        dbus.ObjectPath
	ssid        []byte
	hwAddress   string
	strength    byte
	frequency   uint32
	flags       uint32
	wpaFlags    uint32
	rsnFlags    uint32
	requirePass string
}

type nmConn struct {
	path     dbus.ObjectPath
	settings map[string]map[string]dbus.Variant
	secrets  map[string]map[string]dbus.Variant
	deleted  bool
}

type nmActiveConn struct {
	path       dbus.ObjectPath
	connection dbus.ObjectPath
	specObj    dbus.ObjectPath
	state      uint32
}

// NMBus hosts a mock org.freedesktop.NetworkManager service over D-Bus.
type NMBus struct {
	t    testing.TB
	addr string
	conn *dbus.Conn

	mu sync.Mutex

	wirelessEnabled   bool
	wirelessHWEnabled bool
	mode              uint32 // 2=station, 3=ap
	lastScan          int64
	scanCount         int
	lastHidden        string

	nextConnID int
	nextAPID   int
	nextACID   int

	connections map[dbus.ObjectPath]*nmConn
	aps         map[dbus.ObjectPath]*nmAP
	activeConns map[dbus.ObjectPath]*nmActiveConn

	activeConnPath dbus.ObjectPath
	activeAPPath   dbus.ObjectPath

	agentSender dbus.Sender
	agentPath   dbus.ObjectPath
}

// StartNM starts a private dbus-daemon and exports a mock NetworkManager service.
func StartNM(tb testing.TB) *NMBus {
	tb.Helper()
	return StartNMOnAddr(tb, StartPrivateBus(tb))
}

// StartNMOnAddr exports a mock NetworkManager service on an existing bus address.
func StartNMOnAddr(tb testing.TB, addr string) *NMBus {
	tb.Helper()
	conn := DialAndOwn(tb, addr, nmBusName)

	b := &NMBus{
		t:                 tb,
		addr:              addr,
		conn:              conn,
		wirelessEnabled:   true,
		wirelessHWEnabled: true,
		mode:              nmModeInfra,
		lastScan:          time.Now().UnixMilli(),
		connections:       make(map[dbus.ObjectPath]*nmConn),
		aps:               make(map[dbus.ObjectPath]*nmAP),
		activeConns:       make(map[dbus.ObjectPath]*nmActiveConn),
		activeConnPath:    "/",
		activeAPPath:      "/",
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	// Seed AccessPoints matching IWD fixture.
	homeAP := b.addAP(&nmAP{
		ssid:      []byte(netNameHome),
		hwAddress: "00:11:22:33:44:55",
		strength:  96,
		frequency: 5180,
		flags:     0x1,
		rsnFlags:  0x100,
	})
	b.addAP(&nmAP{
		ssid:        []byte(netNamePSK),
		hwAddress:   "00:11:22:33:44:66",
		strength:    70,
		frequency:   2437,
		flags:       0x1,
		rsnFlags:    0x100,
		requirePass: "guestpass",
	})
	b.addAP(&nmAP{
		ssid:      []byte(netNameEAP),
		hwAddress: "00:11:22:33:44:77",
		strength:  60,
		frequency: 5200,
		flags:     0x1,
		rsnFlags:  0x200,
	})
	b.addAP(&nmAP{
		ssid:      []byte{},
		hwAddress: "11:22:33:44:55:66",
		strength:  46,
		frequency: 2412,
		flags:     0x1,
		rsnFlags:  0x100,
	})

	// Seed saved connections.
	homeConn := b.addConn(
		map[string]map[string]dbus.Variant{
			nmSecConnection: {
				"id":              dbus.MakeVariant(netNameHome),
				"uuid":            dbus.MakeVariant("11111111-1111-1111-1111-111111111111"),
				"type":            dbus.MakeVariant(nmSecWireless),
				nmPropAutoConnect: dbus.MakeVariant(true),
			},
			nmSecWireless: {
				nmPropSSID: dbus.MakeVariant([]byte(netNameHome)),
				nmPropMode: dbus.MakeVariant(nmModeStrInfra),
				"security": dbus.MakeVariant(nmSecSecurity),
			},
			nmSecSecurity: {
				"key-mgmt": dbus.MakeVariant("wpa-psk"),
			},
		},
		map[string]map[string]dbus.Variant{
			nmSecSecurity: {
				nmPropPSK: dbus.MakeVariant("homesecret"),
			},
		},
	)
	b.addConn(
		map[string]map[string]dbus.Variant{
			nmSecConnection: {
				"id":              dbus.MakeVariant(netNameOld),
				"uuid":            dbus.MakeVariant("22222222-2222-2222-2222-222222222222"),
				"type":            dbus.MakeVariant(nmSecWireless),
				nmPropAutoConnect: dbus.MakeVariant(false),
			},
			nmSecWireless: {
				nmPropSSID: dbus.MakeVariant([]byte(netNameOld)),
				nmPropMode: dbus.MakeVariant(nmModeStrInfra),
				"security": dbus.MakeVariant(nmSecSecurity),
			},
			nmSecSecurity: {
				"key-mgmt": dbus.MakeVariant("wpa-psk"),
			},
		},
		map[string]map[string]dbus.Variant{
			nmSecSecurity: {
				nmPropPSK: dbus.MakeVariant("oldsecret"),
			},
		},
	)

	// Start with HomeNet connected.
	acPath := b.addActiveConn(homeConn, homeAP)
	b.activeConnPath = acPath
	b.activeAPPath = homeAP

	// Export root NM object.
	if err := conn.Export(&nmRootObj{bus: b}, nmPath, nmRootIface); err != nil {
		tb.Fatalf("export NM root: %v", err)
	}
	if err := conn.Export(&nmRootProps{bus: b}, nmPath, dbusx.PropertiesIface); err != nil {
		tb.Fatalf("export NM root props: %v", err)
	}

	// Export Settings manager.
	if err := conn.Export(&nmSettingsObj{bus: b}, nmSettingsPath, nmSettingsIface); err != nil {
		tb.Fatalf("export NM Settings: %v", err)
	}

	// Export AgentManager.
	if err := conn.Export(&nmAgentMgrObj{bus: b}, nmAgentManagerPath, nmAgentMgrIface); err != nil {
		tb.Fatalf("export NM AgentManager: %v", err)
	}

	// Export Device.
	if err := conn.Export(&nmDeviceObj{bus: b}, nmDevicePath, nmDeviceIface); err != nil {
		tb.Fatalf("export NM Device: %v", err)
	}
	if err := conn.Export(&nmWirelessObj{bus: b}, nmDevicePath, nmWirelessIface); err != nil {
		tb.Fatalf("export NM Device.Wireless: %v", err)
	}
	if err := conn.Export(&nmDeviceProps{bus: b}, nmDevicePath, dbusx.PropertiesIface); err != nil {
		tb.Fatalf("export NM Device props: %v", err)
	}

	return b
}

func (b *NMBus) addAP(ap *nmAP) dbus.ObjectPath {
	b.nextAPID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/AccessPoint/%d", b.nextAPID))
	ap.path = p
	b.aps[p] = ap
	if err := b.conn.Export(&nmAPObj{}, p, nmAPIface); err != nil {
		b.t.Fatalf("export NM AP %s: %v", p, err)
	}
	if err := b.conn.Export(&nmAPProps{bus: b, path: p}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export NM AP props %s: %v", p, err)
	}
	return p
}

func (b *NMBus) addConn(settings, secrets map[string]map[string]dbus.Variant) dbus.ObjectPath {
	b.nextConnID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/Settings/%d", b.nextConnID))
	if settings == nil {
		settings = make(map[string]map[string]dbus.Variant)
	}
	if secrets == nil {
		secrets = make(map[string]map[string]dbus.Variant)
	}
	c := &nmConn{
		path:     p,
		settings: cloneNMSettings(settings),
		secrets:  cloneNMSettings(secrets),
	}
	extractNMSecrets(c.settings, c.secrets)
	b.connections[p] = c
	if err := b.conn.Export(&nmConnObj{bus: b, path: p}, p, nmConnectionIface); err != nil {
		b.t.Fatalf("export NM Connection %s: %v", p, err)
	}
	return p
}

func (b *NMBus) addActiveConn(connPath, specObj dbus.ObjectPath) dbus.ObjectPath {
	b.nextACID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/ActiveConnection/%d", b.nextACID))
	ac := &nmActiveConn{
		path:       p,
		connection: connPath,
		specObj:    specObj,
		state:      nmActiveStateActivated,
	}
	b.activeConns[p] = ac
	if err := b.conn.Export(&nmActiveConnObj{}, p, nmActiveConnIface); err != nil {
		b.t.Fatalf("export NM ActiveConnection %s: %v", p, err)
	}
	if err := b.conn.Export(&nmActiveConnProps{bus: b, path: p}, p, dbusx.PropertiesIface); err != nil {
		b.t.Fatalf("export NM ActiveConnection props %s: %v", p, err)
	}
	return p
}

// Addr returns the D-Bus address hosting this mock service.
func (b *NMBus) Addr() string {
	return b.addr
}

// AgentRegistered reports whether a secret agent is currently registered.
func (b *NMBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentSender != ""
}

// Known reports whether a saved connection for ssid exists and its autoconnect flag.
func (b *NMBus) Known(ssid string) (autoConnect, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.connections {
		if c.deleted {
			continue
		}
		if nmConnSSID(c.settings) == ssid {
			ac := true
			if connSec, exists := c.settings[nmSecConnection]; exists {
				if v, ok := connSec[nmPropAutoConnect]; ok {
					if bv, ok := v.Value().(bool); ok {
						ac = bv
					}
				}
			}
			return ac, true
		}
	}
	return false, false
}

// ConnectedName returns the SSID of the currently active connection, or "".
func (b *NMBus) ConnectedName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.activeConnPath == "" || b.activeConnPath == "/" {
		return ""
	}
	ac, ok := b.activeConns[b.activeConnPath]
	if !ok || ac.state != nmActiveStateActivated {
		return ""
	}
	if c, ok := b.connections[ac.connection]; ok && !c.deleted {
		return nmConnSSID(c.settings)
	}
	if ap, ok := b.aps[b.activeAPPath]; ok {
		return string(ap.ssid)
	}
	return ""
}

// Mode returns the current device mode ("station" or "ap").
func (b *NMBus) Mode() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mode == nmModeAP {
		return modeAP
	}
	return modeStation
}

// Powered reports whether wireless is enabled.
func (b *NMBus) Powered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wirelessEnabled
}

// APStarted reports whether the device is in AP mode and its SSID.
func (b *NMBus) APStarted() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mode != nmModeAP {
		return false, ""
	}
	if ap, ok := b.aps[b.activeAPPath]; ok {
		return true, string(ap.ssid)
	}
	return true, ""
}

// ScanCount returns the number of RequestScan calls received.
func (b *NMBus) ScanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scanCount
}

// LastHidden returns the most recent hidden SSID added via AddAndActivateConnection.
func (b *NMBus) LastHidden() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastHidden
}

// EnterpriseProfile returns the 802.1X EAP method and identity stored for ssid.
func (b *NMBus) EnterpriseProfile(ssid string) (method, identity string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.connections {
		if c.deleted {
			continue
		}
		if nmConnSSID(c.settings) != ssid {
			continue
		}
		eapSec, exists := c.settings[nmSecEAP]
		if !exists {
			continue
		}
		if v, has := eapSec["eap"]; has {
			switch tv := v.Value().(type) {
			case []string:
				if len(tv) > 0 {
					method = tv[0]
				}
			case string:
				method = tv
			}
		}
		if v, has := eapSec["identity"]; has {
			if s, isStr := v.Value().(string); isStr {
				identity = s
			}
		}
		return method, identity, method != "" || identity != ""
	}
	return "", "", false
}

// EmitWirelessPropertiesChanged emits PropertiesChanged for Device.Wireless
// on the mock device object path.
func (b *NMBus) EmitWirelessPropertiesChanged(changed map[string]dbus.Variant) error {
	return b.conn.Emit(
		nmDevicePath,
		dbusx.PropertiesIface+"."+dbusx.PropertiesChangedMember,
		nmWirelessIface,
		changed,
		[]string{},
	)
}

// EmitAccessPointAdded emits AccessPointAdded for Device.Wireless on the mock
// device object path.
func (b *NMBus) EmitAccessPointAdded(apPath dbus.ObjectPath) error {
	return b.conn.Emit(
		nmDevicePath,
		nmWirelessIface+".AccessPointAdded",
		apPath,
	)
}

func (b *NMBus) findAPByPathOrSSIDLocked(specObj dbus.ObjectPath, ssid string) *nmAP {
	if specObj != "" && specObj != "/" {
		if ap, ok := b.aps[specObj]; ok {
			return ap
		}
	}
	for _, ap := range b.aps {
		if len(ap.ssid) > 0 && string(ap.ssid) == ssid {
			return ap
		}
	}
	return nil
}

func (b *NMBus) deactivateCurrentLocked() {
	if b.activeConnPath != "" && b.activeConnPath != "/" {
		if ac, ok := b.activeConns[b.activeConnPath]; ok {
			ac.state = nmActiveStateDeactivated
		}
	}
	b.activeConnPath = "/"
	b.activeAPPath = "/"
	b.mode = nmModeInfra
}

func (b *NMBus) maybeRequestSecret(
	connPath dbus.ObjectPath,
	settings map[string]map[string]dbus.Variant,
	secrets map[string]map[string]dbus.Variant,
	ap *nmAP,
) *dbus.Error {
	if ap == nil || ap.requirePass == "" {
		return nil
	}
	// Already have PSK stored?
	if hasNMPSK(secrets, ap.requirePass) || hasNMPSK(settings, ap.requirePass) {
		return nil
	}
	// Check if a different non-empty PSK was already provided inline.
	if provided := nmPSKValue(settings); provided != "" && provided != ap.requirePass {
		return dbus.NewError("org.freedesktop.NetworkManager.AgentManager.Failed", []any{fmt.Sprintf("wrong passphrase %q", provided)})
	}
	if provided := nmPSKValue(secrets); provided != "" && provided != ap.requirePass {
		return dbus.NewError("org.freedesktop.NetworkManager.AgentManager.Failed", []any{fmt.Sprintf("wrong passphrase %q", provided)})
	}

	b.mu.Lock()
	agentSender := b.agentSender
	agentPath := b.agentPath
	b.mu.Unlock()

	if agentSender == "" || agentPath == "" {
		return dbus.NewError("org.freedesktop.NetworkManager.AgentManager.NoSecrets", []any{"no secret agent registered"})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var got map[string]map[string]dbus.Variant
	err := b.conn.Object(string(agentSender), agentPath).CallWithContext(
		ctx,
		nmSecretAgentIface+".GetSecrets",
		0,
		cloneNMSettings(settings),
		connPath,
		nmSecSecurity,
		[]string{},
		uint32(0x5),
	).Store(&got)
	if err != nil {
		return toDBusError(err)
	}
	psk := nmPSKValue(got)
	if psk != ap.requirePass {
		return dbus.NewError("org.freedesktop.NetworkManager.AgentManager.Failed", []any{fmt.Sprintf("wrong passphrase %q", psk)})
	}

	b.mu.Lock()
	if c, ok := b.connections[connPath]; ok {
		if c.secrets[nmSecSecurity] == nil {
			c.secrets[nmSecSecurity] = make(map[string]dbus.Variant)
		}
		c.secrets[nmSecSecurity][nmPropPSK] = dbus.MakeVariant(psk)
	}
	b.mu.Unlock()
	return nil
}

// --- Root object ---

type nmRootObj struct{ bus *NMBus }

func (r *nmRootObj) GetDevices() ([]dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{nmDevicePath}, nil
}

func (r *nmRootObj) ActivateConnection(connPath, _ dbus.ObjectPath, specObj dbus.ObjectPath) (dbus.ObjectPath, *dbus.Error) {
	b := r.bus
	b.mu.Lock()
	c, ok := b.connections[connPath]
	if !ok || c.deleted {
		b.mu.Unlock()
		return "/", dbus.NewError(errNMConnNotFound, []any{msgConnNotFound})
	}
	ssid := nmConnSSID(c.settings)
	ap := b.findAPByPathOrSSIDLocked(specObj, ssid)
	settingsCopy := cloneNMSettings(c.settings)
	secretsCopy := cloneNMSettings(c.secrets)
	b.mu.Unlock()

	if derr := b.maybeRequestSecret(connPath, settingsCopy, secretsCopy, ap); derr != nil {
		return "/", derr
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.deactivateCurrentLocked()
	apPath := dbus.ObjectPath("/")
	if ap != nil {
		apPath = ap.path
	}
	acPath := b.addActiveConn(connPath, apPath)
	b.activeConnPath = acPath
	b.activeAPPath = apPath
	if nmConnMode(c.settings) == modeAP {
		b.mode = nmModeAP
	} else {
		b.mode = nmModeInfra
	}
	return acPath, nil
}

func (r *nmRootObj) AddAndActivateConnection(
	settings map[string]map[string]dbus.Variant,
	_ dbus.ObjectPath,
	specObj dbus.ObjectPath,
) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	b := r.bus
	ssid := nmConnSSID(settings)
	mode := nmConnMode(settings)
	hidden := nmConnHidden(settings)

	b.mu.Lock()
	connPath := b.addConn(settings, nil)
	c := b.connections[connPath]
	if hidden {
		b.lastHidden = ssid
	}
	if mode == modeAP {
		b.mode = nmModeAP
		apPath := b.addAP(&nmAP{
			ssid:      []byte(ssid),
			hwAddress: defaultDeviceMAC,
			strength:  100,
			frequency: 2437,
			flags:     0x1,
			rsnFlags:  0x100,
		})
		b.deactivateCurrentLocked()
		b.mode = nmModeAP
		acPath := b.addActiveConn(connPath, apPath)
		b.activeConnPath = acPath
		b.activeAPPath = apPath
		b.mu.Unlock()
		return connPath, acPath, nil
	}

	ap := b.findAPByPathOrSSIDLocked(specObj, ssid)
	settingsCopy := cloneNMSettings(c.settings)
	secretsCopy := cloneNMSettings(c.secrets)
	b.mu.Unlock()

	if derr := b.maybeRequestSecret(connPath, settingsCopy, secretsCopy, ap); derr != nil {
		return "/", "/", derr
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.deactivateCurrentLocked()
	apPath := dbus.ObjectPath("/")
	if ap != nil {
		apPath = ap.path
	}
	acPath := b.addActiveConn(connPath, apPath)
	b.activeConnPath = acPath
	b.activeAPPath = apPath
	b.mode = nmModeInfra
	return connPath, acPath, nil
}

func (r *nmRootObj) DeactivateConnection(activePath dbus.ObjectPath) *dbus.Error {
	b := r.bus
	b.mu.Lock()
	defer b.mu.Unlock()
	if ac, ok := b.activeConns[activePath]; ok {
		ac.state = nmActiveStateDeactivated
	}
	if b.activeConnPath == activePath || activePath == "/" {
		b.deactivateCurrentLocked()
	}
	return nil
}

type nmRootProps struct{ bus *NMBus }

func (p *nmRootProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != nmRootIface {
		return dbus.Variant{}, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case nmPropWirelessEnabled:
		return dbus.MakeVariant(p.bus.wirelessEnabled), nil
	case nmPropWirelessHWEnabled:
		return dbus.MakeVariant(p.bus.wirelessHWEnabled), nil
	default:
		return dbus.Variant{}, dbus.NewError(errUnknownProperty, []any{prop})
	}
}

func (p *nmRootProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != nmRootIface {
		return nil, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return map[string]dbus.Variant{
		nmPropWirelessEnabled:   dbus.MakeVariant(p.bus.wirelessEnabled),
		nmPropWirelessHWEnabled: dbus.MakeVariant(p.bus.wirelessHWEnabled),
	}, nil
}

func (p *nmRootProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != nmRootIface {
		return dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case nmPropWirelessEnabled:
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError(errInvalidArgs, []any{msgExpectedBool})
		}
		p.bus.wirelessEnabled = b
		return nil
	default:
		return dbus.NewError(errUnknownProperty, []any{prop})
	}
}

// --- Settings ---

type nmSettingsObj struct{ bus *NMBus }

func (s *nmSettingsObj) ListConnections() ([]dbus.ObjectPath, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	out := make([]dbus.ObjectPath, 0, len(s.bus.connections))
	for p, c := range s.bus.connections {
		if !c.deleted {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *nmSettingsObj) AddConnection(settings map[string]map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	p := s.bus.addConn(settings, nil)
	return p, nil
}

type nmConnObj struct {
	bus  *NMBus
	path dbus.ObjectPath
}

func (c *nmConnObj) GetSettings() (map[string]map[string]dbus.Variant, *dbus.Error) {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return nil, dbus.NewError(errNMConnNotFound, []any{msgConnNotFound})
	}
	return cloneNMSettings(conn.settings), nil
}

func (c *nmConnObj) Update(settings map[string]map[string]dbus.Variant) *dbus.Error {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return dbus.NewError(errNMConnNotFound, []any{msgConnNotFound})
	}
	conn.settings = cloneNMSettings(settings)
	extractNMSecrets(conn.settings, conn.secrets)
	return nil
}

func (c *nmConnObj) Delete() *dbus.Error {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return dbus.NewError(errNMConnNotFound, []any{msgConnNotFound})
	}
	conn.deleted = true
	if c.bus.activeConnPath != "" && c.bus.activeConnPath != "/" {
		if ac, exists := c.bus.activeConns[c.bus.activeConnPath]; exists && ac.connection == c.path {
			c.bus.deactivateCurrentLocked()
		}
	}
	return nil
}

func (c *nmConnObj) GetSecrets(settingName string) (map[string]map[string]dbus.Variant, *dbus.Error) {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return nil, dbus.NewError(errNMConnNotFound, []any{msgConnNotFound})
	}
	if settingName != "" {
		if sec, exists := conn.secrets[settingName]; exists {
			return map[string]map[string]dbus.Variant{
				settingName: cloneVariantMap(sec),
			}, nil
		}
		return map[string]map[string]dbus.Variant{}, nil
	}
	return cloneNMSettings(conn.secrets), nil
}

// --- AgentManager ---

type nmAgentMgrObj struct{ bus *NMBus }

func (m *nmAgentMgrObj) Register(sender dbus.Sender, _ string) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = sender
	m.bus.agentPath = nmSecretAgentPath
	return nil
}

func (m *nmAgentMgrObj) Unregister() *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = ""
	m.bus.agentPath = ""
	return nil
}

// --- Device ---

type nmDeviceObj struct{ bus *NMBus }

func (d *nmDeviceObj) Disconnect() *dbus.Error {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	d.bus.deactivateCurrentLocked()
	return nil
}

type nmWirelessObj struct{ bus *NMBus }

func (w *nmWirelessObj) GetAllAccessPoints() ([]dbus.ObjectPath, *dbus.Error) {
	w.bus.mu.Lock()
	defer w.bus.mu.Unlock()
	return w.bus.apPathsLocked(), nil
}

func (w *nmWirelessObj) RequestScan(_ map[string]dbus.Variant) *dbus.Error {
	w.bus.mu.Lock()
	defer w.bus.mu.Unlock()
	w.bus.scanCount++
	w.bus.lastScan = time.Now().UnixMilli()
	return nil
}

func (b *NMBus) apPathsLocked() []dbus.ObjectPath {
	out := make([]dbus.ObjectPath, 0, len(b.aps))
	for p := range b.aps {
		out = append(out, p)
	}
	return out
}

func (b *NMBus) devicePropsLocked() map[string]dbus.Variant {
	state := nmDeviceStateDisconnected
	if b.activeConnPath != "" && b.activeConnPath != "/" {
		if ac, ok := b.activeConns[b.activeConnPath]; ok && ac.state == nmActiveStateActivated {
			state = nmDeviceStateActivated
		}
	}
	acPath := b.activeConnPath
	if acPath == "" {
		acPath = "/"
	}
	return map[string]dbus.Variant{
		"Interface":        dbus.MakeVariant(defaultDeviceName),
		"DeviceType":       dbus.MakeVariant(nmDeviceTypeWiFi),
		"Managed":          dbus.MakeVariant(true),
		"Driver":           dbus.MakeVariant("iwlwifi-e2e"),
		propState:          dbus.MakeVariant(state),
		"ActiveConnection": dbus.MakeVariant(acPath),
		propHwAddress:      dbus.MakeVariant(defaultDeviceMAC),
		"PermHwAddress":    dbus.MakeVariant(defaultDeviceMAC),
	}
}

func (b *NMBus) wirelessPropsLocked() map[string]dbus.Variant {
	activeAP := b.activeAPPath
	if activeAP == "" {
		activeAP = "/"
	}
	return map[string]dbus.Variant{
		propHwAddress:          dbus.MakeVariant(defaultDeviceMAC),
		"PermHwAddress":        dbus.MakeVariant(defaultDeviceMAC),
		propMode:               dbus.MakeVariant(b.mode),
		"WirelessCapabilities": dbus.MakeVariant(nmWirelessCapAP),
		"ActiveAccessPoint":    dbus.MakeVariant(activeAP),
		"AccessPoints":         dbus.MakeVariant(b.apPathsLocked()),
		"LastScan":             dbus.MakeVariant(b.lastScan),
	}
}

type nmDeviceProps struct{ bus *NMBus }

func (p *nmDeviceProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	var props map[string]dbus.Variant
	switch iface {
	case nmDeviceIface:
		props = p.bus.devicePropsLocked()
	case nmWirelessIface:
		props = p.bus.wirelessPropsLocked()
	default:
		return dbus.Variant{}, dbus.NewError(errUnknownInterface, []any{iface})
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError(errUnknownProperty, []any{prop})
	}
	return v, nil
}

func (p *nmDeviceProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch iface {
	case nmDeviceIface:
		return p.bus.devicePropsLocked(), nil
	case nmWirelessIface:
		return p.bus.wirelessPropsLocked(), nil
	default:
		return nil, dbus.NewError(errUnknownInterface, []any{iface})
	}
}

// --- AccessPoint ---

type nmAPObj struct{}

type nmAPProps struct {
	bus  *NMBus
	path dbus.ObjectPath
}

func (p *nmAPProps) propsLocked() (map[string]dbus.Variant, *dbus.Error) {
	ap, ok := p.bus.aps[p.path]
	if !ok {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.UnknownAccessPoint", []any{"access point not found"})
	}
	return map[string]dbus.Variant{
		"Ssid":        dbus.MakeVariant(append([]byte(nil), ap.ssid...)),
		propHwAddress: dbus.MakeVariant(ap.hwAddress),
		"Strength":    dbus.MakeVariant(ap.strength),
		propFrequency: dbus.MakeVariant(ap.frequency),
		"Flags":       dbus.MakeVariant(ap.flags),
		"WpaFlags":    dbus.MakeVariant(ap.wpaFlags),
		"RsnFlags":    dbus.MakeVariant(ap.rsnFlags),
	}, nil
}

func (p *nmAPProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != nmAPIface {
		return dbus.Variant{}, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	props, derr := p.propsLocked()
	if derr != nil {
		return dbus.Variant{}, derr
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError(errUnknownProperty, []any{prop})
	}
	return v, nil
}

func (p *nmAPProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != nmAPIface {
		return nil, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return p.propsLocked()
}

// --- ActiveConnection ---

type nmActiveConnObj struct{}

type nmActiveConnProps struct {
	bus  *NMBus
	path dbus.ObjectPath
}

func (p *nmActiveConnProps) propsLocked() (map[string]dbus.Variant, *dbus.Error) {
	ac, ok := p.bus.activeConns[p.path]
	if !ok {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.UnknownConnection", []any{"active connection not found"})
	}
	return map[string]dbus.Variant{
		"Connection":     dbus.MakeVariant(ac.connection),
		"SpecificObject": dbus.MakeVariant(ac.specObj),
		propState:        dbus.MakeVariant(ac.state),
	}, nil
}

func (p *nmActiveConnProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != nmActiveConnIface {
		return dbus.Variant{}, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	props, derr := p.propsLocked()
	if derr != nil {
		return dbus.Variant{}, derr
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError(errUnknownProperty, []any{prop})
	}
	return v, nil
}

func (p *nmActiveConnProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != nmActiveConnIface {
		return nil, dbus.NewError(errUnknownInterface, []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return p.propsLocked()
}

// --- Helpers ---

func cloneVariantMap(in map[string]dbus.Variant) map[string]dbus.Variant {
	out := make(map[string]dbus.Variant, len(in))
	maps.Copy(out, in)
	return out
}

func cloneNMSettings(in map[string]map[string]dbus.Variant) map[string]map[string]dbus.Variant {
	out := make(map[string]map[string]dbus.Variant, len(in))
	for sec, m := range in {
		out[sec] = cloneVariantMap(m)
	}
	return out
}

func extractNMSecrets(settings, secrets map[string]map[string]dbus.Variant) {
	if sec, ok := settings[nmSecSecurity]; ok {
		if v, has := sec[nmPropPSK]; has {
			if psk, isStr := v.Value().(string); isStr && psk != "" {
				if secrets[nmSecSecurity] == nil {
					secrets[nmSecSecurity] = make(map[string]dbus.Variant)
				}
				secrets[nmSecSecurity][nmPropPSK] = dbus.MakeVariant(psk)
			}
		}
	}
	if sec, ok := settings[nmSecEAP]; ok {
		if v, has := sec["password"]; has {
			if pw, isStr := v.Value().(string); isStr && pw != "" {
				if secrets[nmSecEAP] == nil {
					secrets[nmSecEAP] = make(map[string]dbus.Variant)
				}
				secrets[nmSecEAP]["password"] = dbus.MakeVariant(pw)
			}
		}
	}
}

func nmConnSSID(settings map[string]map[string]dbus.Variant) string {
	if w, ok := settings[nmSecWireless]; ok {
		if v, has := w[nmPropSSID]; has {
			switch tv := v.Value().(type) {
			case []byte:
				return string(tv)
			case string:
				return tv
			}
		}
	}
	if c, ok := settings[nmSecConnection]; ok {
		if v, has := c["id"]; has {
			if s, isStr := v.Value().(string); isStr {
				return s
			}
		}
	}
	return ""
}

func nmConnMode(settings map[string]map[string]dbus.Variant) string {
	if w, ok := settings[nmSecWireless]; ok {
		if v, has := w[nmPropMode]; has {
			if s, isStr := v.Value().(string); isStr {
				return s
			}
		}
	}
	return nmModeStrInfra
}

func nmConnHidden(settings map[string]map[string]dbus.Variant) bool {
	if w, ok := settings[nmSecWireless]; ok {
		if v, has := w["hidden"]; has {
			if b, isBool := v.Value().(bool); isBool {
				return b
			}
		}
	}
	return false
}

func nmPSKValue(m map[string]map[string]dbus.Variant) string {
	if sec, ok := m[nmSecSecurity]; ok {
		if v, has := sec[nmPropPSK]; has {
			if s, isStr := v.Value().(string); isStr {
				return s
			}
		}
	}
	return ""
}

func hasNMPSK(m map[string]map[string]dbus.Variant, want string) bool {
	got := nmPSKValue(m)
	return got != "" && strings.EqualFold(got, want)
}
