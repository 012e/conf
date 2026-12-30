//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	fakeNMBusName          = "org.freedesktop.NetworkManager"
	fakeNMPath             = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	fakeNMSettingsPath     = dbus.ObjectPath("/org/freedesktop/NetworkManager/Settings")
	fakeNMAgentManagerPath = dbus.ObjectPath("/org/freedesktop/NetworkManager/AgentManager")
	fakeNMDevicePath       = dbus.ObjectPath("/org/freedesktop/NetworkManager/Devices/1")
	fakeNMSecretAgentPath  = dbus.ObjectPath("/org/freedesktop/NetworkManager/SecretAgent")

	fakeNMRootIface        = "org.freedesktop.NetworkManager"
	fakeNMSettingsIface    = "org.freedesktop.NetworkManager.Settings"
	fakeNMConnectionIface  = "org.freedesktop.NetworkManager.Settings.Connection"
	fakeNMAgentMgrIface    = "org.freedesktop.NetworkManager.AgentManager"
	fakeNMSecretAgentIface = "org.freedesktop.NetworkManager.SecretAgent"
	fakeNMDeviceIface      = "org.freedesktop.NetworkManager.Device"
	fakeNMWirelessIface    = "org.freedesktop.NetworkManager.Device.Wireless"
	fakeNMAPIface          = "org.freedesktop.NetworkManager.AccessPoint"
	fakeNMActiveConnIface  = "org.freedesktop.NetworkManager.Connection.Active"
	fakeNMPropsIface       = "org.freedesktop.DBus.Properties"

	fakeNMDeviceStateDisconnected uint32 = 30
	fakeNMDeviceStateActivated    uint32 = 100
	fakeNMDeviceTypeWiFi          uint32 = 2
	fakeNMModeInfra               uint32 = 2
	fakeNMModeAP                  uint32 = 3
	fakeNMWirelessCapAP           uint32 = 0x40
	fakeNMActiveStateActivated    uint32 = 2
	fakeNMActiveStateDeactivated  uint32 = 4
)

type fakeNMAP struct {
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

type fakeNMConn struct {
	path     dbus.ObjectPath
	settings map[string]map[string]dbus.Variant
	secrets  map[string]map[string]dbus.Variant
	deleted  bool
}

type fakeNMActiveConn struct {
	path       dbus.ObjectPath
	connection dbus.ObjectPath
	specObj    dbus.ObjectPath
	state      uint32
}

type fakeNMBus struct {
	t    *testing.T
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

	connections map[dbus.ObjectPath]*fakeNMConn
	aps         map[dbus.ObjectPath]*fakeNMAP
	activeConns map[dbus.ObjectPath]*fakeNMActiveConn

	activeConnPath dbus.ObjectPath
	activeAPPath   dbus.ObjectPath

	agentSender dbus.Sender
	agentPath   dbus.ObjectPath
}

func startFakeNM(t *testing.T) *fakeNMBus {
	t.Helper()
	return startFakeNMOnAddr(t, startPrivateDBus(t))
}

func startFakeNMOnAddr(t *testing.T, addr string) *fakeNMBus {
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

	reply, err := conn.RequestName(fakeNMBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("request name %s: %v", fakeNMBusName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		t.Fatalf("request name %s got reply %d, want primary owner", fakeNMBusName, reply)
	}

	b := &fakeNMBus{
		t:                 t,
		addr:              addr,
		conn:              conn,
		wirelessEnabled:   true,
		wirelessHWEnabled: true,
		mode:              fakeNMModeInfra,
		lastScan:          time.Now().UnixMilli(),
		connections:       make(map[dbus.ObjectPath]*fakeNMConn),
		aps:               make(map[dbus.ObjectPath]*fakeNMAP),
		activeConns:       make(map[dbus.ObjectPath]*fakeNMActiveConn),
		activeConnPath:    "/",
		activeAPPath:      "/",
	}

	t.Cleanup(func() {
		_ = conn.Close()
	})

	// Seed AccessPoints matching fakeIWD fixture.
	homeAP := b.addAP(&fakeNMAP{
		ssid:      []byte("HomeNet"),
		hwAddress: "00:11:22:33:44:55",
		strength:  96,
		frequency: 5180,
		flags:     0x1,
		rsnFlags:  0x100,
	})
	b.addAP(&fakeNMAP{
		ssid:        []byte("GuestPSK"),
		hwAddress:   "00:11:22:33:44:66",
		strength:    70,
		frequency:   2437,
		flags:       0x1,
		rsnFlags:    0x100,
		requirePass: "guestpass",
	})
	b.addAP(&fakeNMAP{
		ssid:      []byte("CorpEAP"),
		hwAddress: "00:11:22:33:44:77",
		strength:  60,
		frequency: 5200,
		flags:     0x1,
		rsnFlags:  0x200,
	})
	b.addAP(&fakeNMAP{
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
			"connection": {
				"id":          dbus.MakeVariant("HomeNet"),
				"uuid":        dbus.MakeVariant("11111111-1111-1111-1111-111111111111"),
				"type":        dbus.MakeVariant("802-11-wireless"),
				"autoconnect": dbus.MakeVariant(true),
			},
			"802-11-wireless": {
				"ssid":     dbus.MakeVariant([]byte("HomeNet")),
				"mode":     dbus.MakeVariant("infrastructure"),
				"security": dbus.MakeVariant("802-11-wireless-security"),
			},
			"802-11-wireless-security": {
				"key-mgmt": dbus.MakeVariant("wpa-psk"),
			},
		},
		map[string]map[string]dbus.Variant{
			"802-11-wireless-security": {
				"psk": dbus.MakeVariant("homesecret"),
			},
		},
	)
	b.addConn(
		map[string]map[string]dbus.Variant{
			"connection": {
				"id":          dbus.MakeVariant("OldNet"),
				"uuid":        dbus.MakeVariant("22222222-2222-2222-2222-222222222222"),
				"type":        dbus.MakeVariant("802-11-wireless"),
				"autoconnect": dbus.MakeVariant(false),
			},
			"802-11-wireless": {
				"ssid":     dbus.MakeVariant([]byte("OldNet")),
				"mode":     dbus.MakeVariant("infrastructure"),
				"security": dbus.MakeVariant("802-11-wireless-security"),
			},
			"802-11-wireless-security": {
				"key-mgmt": dbus.MakeVariant("wpa-psk"),
			},
		},
		map[string]map[string]dbus.Variant{
			"802-11-wireless-security": {
				"psk": dbus.MakeVariant("oldsecret"),
			},
		},
	)

	// Start with HomeNet connected.
	acPath := b.addActiveConn(homeConn, homeAP)
	b.activeConnPath = acPath
	b.activeAPPath = homeAP

	// Export root NM object.
	if err := conn.Export(&fakeNMRootObj{bus: b}, fakeNMPath, fakeNMRootIface); err != nil {
		t.Fatalf("export NM root: %v", err)
	}
	if err := conn.Export(&fakeNMRootProps{bus: b}, fakeNMPath, fakeNMPropsIface); err != nil {
		t.Fatalf("export NM root props: %v", err)
	}

	// Export Settings manager.
	if err := conn.Export(&fakeNMSettingsObj{bus: b}, fakeNMSettingsPath, fakeNMSettingsIface); err != nil {
		t.Fatalf("export NM Settings: %v", err)
	}

	// Export AgentManager.
	if err := conn.Export(&fakeNMAgentMgrObj{bus: b}, fakeNMAgentManagerPath, fakeNMAgentMgrIface); err != nil {
		t.Fatalf("export NM AgentManager: %v", err)
	}

	// Export Device.
	if err := conn.Export(&fakeNMDeviceObj{bus: b}, fakeNMDevicePath, fakeNMDeviceIface); err != nil {
		t.Fatalf("export NM Device: %v", err)
	}
	if err := conn.Export(&fakeNMWirelessObj{bus: b}, fakeNMDevicePath, fakeNMWirelessIface); err != nil {
		t.Fatalf("export NM Device.Wireless: %v", err)
	}
	if err := conn.Export(&fakeNMDeviceProps{bus: b}, fakeNMDevicePath, fakeNMPropsIface); err != nil {
		t.Fatalf("export NM Device props: %v", err)
	}

	return b
}

func (b *fakeNMBus) addAP(ap *fakeNMAP) dbus.ObjectPath {
	b.nextAPID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/AccessPoint/%d", b.nextAPID))
	ap.path = p
	b.aps[p] = ap
	if err := b.conn.Export(&fakeNMAPObj{}, p, fakeNMAPIface); err != nil {
		b.t.Fatalf("export NM AP %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeNMAPProps{bus: b, path: p}, p, fakeNMPropsIface); err != nil {
		b.t.Fatalf("export NM AP props %s: %v", p, err)
	}
	return p
}

func (b *fakeNMBus) addConn(settings, secrets map[string]map[string]dbus.Variant) dbus.ObjectPath {
	b.nextConnID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/Settings/%d", b.nextConnID))
	if settings == nil {
		settings = make(map[string]map[string]dbus.Variant)
	}
	if secrets == nil {
		secrets = make(map[string]map[string]dbus.Variant)
	}
	c := &fakeNMConn{
		path:     p,
		settings: cloneNMSettings(settings),
		secrets:  cloneNMSettings(secrets),
	}
	extractNMSecrets(c.settings, c.secrets)
	b.connections[p] = c
	if err := b.conn.Export(&fakeNMConnObj{bus: b, path: p}, p, fakeNMConnectionIface); err != nil {
		b.t.Fatalf("export NM Connection %s: %v", p, err)
	}
	return p
}

func (b *fakeNMBus) addActiveConn(connPath, specObj dbus.ObjectPath) dbus.ObjectPath {
	b.nextACID++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/NetworkManager/ActiveConnection/%d", b.nextACID))
	ac := &fakeNMActiveConn{
		path:       p,
		connection: connPath,
		specObj:    specObj,
		state:      fakeNMActiveStateActivated,
	}
	b.activeConns[p] = ac
	if err := b.conn.Export(&fakeNMActiveConnObj{}, p, fakeNMActiveConnIface); err != nil {
		b.t.Fatalf("export NM ActiveConnection %s: %v", p, err)
	}
	if err := b.conn.Export(&fakeNMActiveConnProps{bus: b, path: p}, p, fakeNMPropsIface); err != nil {
		b.t.Fatalf("export NM ActiveConnection props %s: %v", p, err)
	}
	return p
}

func (b *fakeNMBus) EnvOption() envOption {
	return withEnv("DBUS_SYSTEM_BUS_ADDRESS", b.addr)
}

func (b *fakeNMBus) AgentRegistered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentSender != ""
}

func (b *fakeNMBus) Known(ssid string) (autoConnect bool, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.connections {
		if c.deleted {
			continue
		}
		if nmConnSSID(c.settings) == ssid {
			ac := true
			if connSec, exists := c.settings["connection"]; exists {
				if v, ok := connSec["autoconnect"]; ok {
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

func (b *fakeNMBus) ConnectedName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.activeConnPath == "" || b.activeConnPath == "/" {
		return ""
	}
	ac, ok := b.activeConns[b.activeConnPath]
	if !ok || ac.state != fakeNMActiveStateActivated {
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

func (b *fakeNMBus) Mode() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mode == fakeNMModeAP {
		return "ap"
	}
	return "station"
}

func (b *fakeNMBus) Powered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wirelessEnabled
}

func (b *fakeNMBus) APStarted() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mode != fakeNMModeAP {
		return false, ""
	}
	if ap, ok := b.aps[b.activeAPPath]; ok {
		return true, string(ap.ssid)
	}
	return true, ""
}

func (b *fakeNMBus) ScanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scanCount
}

func (b *fakeNMBus) LastHidden() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastHidden
}

func (b *fakeNMBus) EnterpriseProfile(ssid string) (method string, identity string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.connections {
		if c.deleted {
			continue
		}
		if nmConnSSID(c.settings) != ssid {
			continue
		}
		eapSec, exists := c.settings["802-1x"]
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

func (b *fakeNMBus) findAPByPathOrSSIDLocked(specObj dbus.ObjectPath, ssid string) *fakeNMAP {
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

func (b *fakeNMBus) deactivateCurrentLocked() {
	if b.activeConnPath != "" && b.activeConnPath != "/" {
		if ac, ok := b.activeConns[b.activeConnPath]; ok {
			ac.state = fakeNMActiveStateDeactivated
		}
	}
	b.activeConnPath = "/"
	b.activeAPPath = "/"
	b.mode = fakeNMModeInfra
}

func (b *fakeNMBus) maybeRequestSecret(
	connPath dbus.ObjectPath,
	settings map[string]map[string]dbus.Variant,
	secrets map[string]map[string]dbus.Variant,
	ap *fakeNMAP,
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
		fakeNMSecretAgentIface+".GetSecrets",
		0,
		cloneNMSettings(settings),
		connPath,
		"802-11-wireless-security",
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
		if c.secrets["802-11-wireless-security"] == nil {
			c.secrets["802-11-wireless-security"] = make(map[string]dbus.Variant)
		}
		c.secrets["802-11-wireless-security"]["psk"] = dbus.MakeVariant(psk)
	}
	b.mu.Unlock()
	return nil
}

// --- Root object ---

type fakeNMRootObj struct{ bus *fakeNMBus }

func (r *fakeNMRootObj) GetDevices() ([]dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{fakeNMDevicePath}, nil
}

func (r *fakeNMRootObj) ActivateConnection(connPath, _ dbus.ObjectPath, specObj dbus.ObjectPath) (dbus.ObjectPath, *dbus.Error) {
	b := r.bus
	b.mu.Lock()
	c, ok := b.connections[connPath]
	if !ok || c.deleted {
		b.mu.Unlock()
		return "/", dbus.NewError("org.freedesktop.NetworkManager.Settings.ConnectionNotFound", []any{"connection not found"})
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
	if nmConnMode(c.settings) == "ap" {
		b.mode = fakeNMModeAP
	} else {
		b.mode = fakeNMModeInfra
	}
	return acPath, nil
}

func (r *fakeNMRootObj) AddAndActivateConnection(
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
	var ap *fakeNMAP
	if mode == "ap" {
		b.mode = fakeNMModeAP
		apPath := b.addAP(&fakeNMAP{
			ssid:      []byte(ssid),
			hwAddress: "AA:BB:CC:DD:EE:11",
			strength:  100,
			frequency: 2437,
			flags:     0x1,
			rsnFlags:  0x100,
		})
		b.deactivateCurrentLocked()
		b.mode = fakeNMModeAP
		acPath := b.addActiveConn(connPath, apPath)
		b.activeConnPath = acPath
		b.activeAPPath = apPath
		b.mu.Unlock()
		return connPath, acPath, nil
	}

	ap = b.findAPByPathOrSSIDLocked(specObj, ssid)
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
	b.mode = fakeNMModeInfra
	return connPath, acPath, nil
}

func (r *fakeNMRootObj) DeactivateConnection(activePath dbus.ObjectPath) *dbus.Error {
	b := r.bus
	b.mu.Lock()
	defer b.mu.Unlock()
	if ac, ok := b.activeConns[activePath]; ok {
		ac.state = fakeNMActiveStateDeactivated
	}
	if b.activeConnPath == activePath || activePath == "/" {
		b.deactivateCurrentLocked()
	}
	return nil
}

type fakeNMRootProps struct{ bus *fakeNMBus }

func (p *fakeNMRootProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != fakeNMRootIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case "WirelessEnabled":
		return dbus.MakeVariant(p.bus.wirelessEnabled), nil
	case "WirelessHardwareEnabled":
		return dbus.MakeVariant(p.bus.wirelessHWEnabled), nil
	default:
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
}

func (p *fakeNMRootProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != fakeNMRootIface {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return map[string]dbus.Variant{
		"WirelessEnabled":         dbus.MakeVariant(p.bus.wirelessEnabled),
		"WirelessHardwareEnabled": dbus.MakeVariant(p.bus.wirelessHWEnabled),
	}, nil
}

func (p *fakeNMRootProps) Set(iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != fakeNMRootIface {
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch prop {
	case "WirelessEnabled":
		b, ok := val.Value().(bool)
		if !ok {
			return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"expected bool"})
		}
		p.bus.wirelessEnabled = b
		return nil
	default:
		return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
}

// --- Settings ---

type fakeNMSettingsObj struct{ bus *fakeNMBus }

func (s *fakeNMSettingsObj) ListConnections() ([]dbus.ObjectPath, *dbus.Error) {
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

func (s *fakeNMSettingsObj) AddConnection(settings map[string]map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	p := s.bus.addConn(settings, nil)
	return p, nil
}

type fakeNMConnObj struct {
	bus  *fakeNMBus
	path dbus.ObjectPath
}

func (c *fakeNMConnObj) GetSettings() (map[string]map[string]dbus.Variant, *dbus.Error) {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.Settings.ConnectionNotFound", []any{"connection not found"})
	}
	return cloneNMSettings(conn.settings), nil
}

func (c *fakeNMConnObj) Update(settings map[string]map[string]dbus.Variant) *dbus.Error {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return dbus.NewError("org.freedesktop.NetworkManager.Settings.ConnectionNotFound", []any{"connection not found"})
	}
	conn.settings = cloneNMSettings(settings)
	extractNMSecrets(conn.settings, conn.secrets)
	return nil
}

func (c *fakeNMConnObj) Delete() *dbus.Error {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return dbus.NewError("org.freedesktop.NetworkManager.Settings.ConnectionNotFound", []any{"connection not found"})
	}
	conn.deleted = true
	if c.bus.activeConnPath != "" && c.bus.activeConnPath != "/" {
		if ac, exists := c.bus.activeConns[c.bus.activeConnPath]; exists && ac.connection == c.path {
			c.bus.deactivateCurrentLocked()
		}
	}
	return nil
}

func (c *fakeNMConnObj) GetSecrets(settingName string) (map[string]map[string]dbus.Variant, *dbus.Error) {
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	conn, ok := c.bus.connections[c.path]
	if !ok || conn.deleted {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.Settings.ConnectionNotFound", []any{"connection not found"})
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

type fakeNMAgentMgrObj struct{ bus *fakeNMBus }

func (m *fakeNMAgentMgrObj) Register(sender dbus.Sender, _ string) *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = sender
	m.bus.agentPath = fakeNMSecretAgentPath
	return nil
}

func (m *fakeNMAgentMgrObj) Unregister() *dbus.Error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.agentSender = ""
	m.bus.agentPath = ""
	return nil
}

// --- Device ---

type fakeNMDeviceObj struct{ bus *fakeNMBus }

func (d *fakeNMDeviceObj) Disconnect() *dbus.Error {
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	d.bus.deactivateCurrentLocked()
	return nil
}

type fakeNMWirelessObj struct{ bus *fakeNMBus }

func (w *fakeNMWirelessObj) GetAllAccessPoints() ([]dbus.ObjectPath, *dbus.Error) {
	w.bus.mu.Lock()
	defer w.bus.mu.Unlock()
	return w.bus.apPathsLocked(), nil
}

func (w *fakeNMWirelessObj) RequestScan(_ map[string]dbus.Variant) *dbus.Error {
	w.bus.mu.Lock()
	defer w.bus.mu.Unlock()
	w.bus.scanCount++
	w.bus.lastScan = time.Now().UnixMilli()
	return nil
}

func (b *fakeNMBus) apPathsLocked() []dbus.ObjectPath {
	out := make([]dbus.ObjectPath, 0, len(b.aps))
	for p := range b.aps {
		out = append(out, p)
	}
	return out
}

func (b *fakeNMBus) devicePropsLocked() map[string]dbus.Variant {
	state := fakeNMDeviceStateDisconnected
	if b.activeConnPath != "" && b.activeConnPath != "/" {
		if ac, ok := b.activeConns[b.activeConnPath]; ok && ac.state == fakeNMActiveStateActivated {
			state = fakeNMDeviceStateActivated
		}
	}
	acPath := b.activeConnPath
	if acPath == "" {
		acPath = "/"
	}
	return map[string]dbus.Variant{
		"Interface":        dbus.MakeVariant("wlan0"),
		"DeviceType":       dbus.MakeVariant(fakeNMDeviceTypeWiFi),
		"Managed":          dbus.MakeVariant(true),
		"Driver":           dbus.MakeVariant("iwlwifi-e2e"),
		"State":            dbus.MakeVariant(state),
		"ActiveConnection": dbus.MakeVariant(acPath),
		"HwAddress":        dbus.MakeVariant("AA:BB:CC:DD:EE:11"),
		"PermHwAddress":    dbus.MakeVariant("AA:BB:CC:DD:EE:11"),
	}
}

func (b *fakeNMBus) wirelessPropsLocked() map[string]dbus.Variant {
	activeAP := b.activeAPPath
	if activeAP == "" {
		activeAP = "/"
	}
	return map[string]dbus.Variant{
		"HwAddress":            dbus.MakeVariant("AA:BB:CC:DD:EE:11"),
		"PermHwAddress":        dbus.MakeVariant("AA:BB:CC:DD:EE:11"),
		"Mode":                 dbus.MakeVariant(b.mode),
		"WirelessCapabilities": dbus.MakeVariant(fakeNMWirelessCapAP),
		"ActiveAccessPoint":    dbus.MakeVariant(activeAP),
		"AccessPoints":         dbus.MakeVariant(b.apPathsLocked()),
		"LastScan":             dbus.MakeVariant(b.lastScan),
	}
}

type fakeNMDeviceProps struct{ bus *fakeNMBus }

func (p *fakeNMDeviceProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	var props map[string]dbus.Variant
	switch iface {
	case fakeNMDeviceIface:
		props = p.bus.devicePropsLocked()
	case fakeNMWirelessIface:
		props = p.bus.wirelessPropsLocked()
	default:
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return v, nil
}

func (p *fakeNMDeviceProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	switch iface {
	case fakeNMDeviceIface:
		return p.bus.devicePropsLocked(), nil
	case fakeNMWirelessIface:
		return p.bus.wirelessPropsLocked(), nil
	default:
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
}

// --- AccessPoint ---

type fakeNMAPObj struct{}

type fakeNMAPProps struct {
	bus  *fakeNMBus
	path dbus.ObjectPath
}

func (p *fakeNMAPProps) propsLocked() (map[string]dbus.Variant, *dbus.Error) {
	ap, ok := p.bus.aps[p.path]
	if !ok {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.UnknownAccessPoint", []any{"access point not found"})
	}
	return map[string]dbus.Variant{
		"Ssid":      dbus.MakeVariant(append([]byte(nil), ap.ssid...)),
		"HwAddress": dbus.MakeVariant(ap.hwAddress),
		"Strength":  dbus.MakeVariant(ap.strength),
		"Frequency": dbus.MakeVariant(ap.frequency),
		"Flags":     dbus.MakeVariant(ap.flags),
		"WpaFlags":  dbus.MakeVariant(ap.wpaFlags),
		"RsnFlags":  dbus.MakeVariant(ap.rsnFlags),
	}, nil
}

func (p *fakeNMAPProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != fakeNMAPIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	props, derr := p.propsLocked()
	if derr != nil {
		return dbus.Variant{}, derr
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return v, nil
}

func (p *fakeNMAPProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != fakeNMAPIface {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return p.propsLocked()
}

// --- ActiveConnection ---

type fakeNMActiveConnObj struct{}

type fakeNMActiveConnProps struct {
	bus  *fakeNMBus
	path dbus.ObjectPath
}

func (p *fakeNMActiveConnProps) propsLocked() (map[string]dbus.Variant, *dbus.Error) {
	ac, ok := p.bus.activeConns[p.path]
	if !ok {
		return nil, dbus.NewError("org.freedesktop.NetworkManager.UnknownConnection", []any{"active connection not found"})
	}
	return map[string]dbus.Variant{
		"Connection":     dbus.MakeVariant(ac.connection),
		"SpecificObject": dbus.MakeVariant(ac.specObj),
		"State":          dbus.MakeVariant(ac.state),
	}, nil
}

func (p *fakeNMActiveConnProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != fakeNMActiveConnIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	props, derr := p.propsLocked()
	if derr != nil {
		return dbus.Variant{}, derr
	}
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{prop})
	}
	return v, nil
}

func (p *fakeNMActiveConnProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != fakeNMActiveConnIface {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.bus.mu.Lock()
	defer p.bus.mu.Unlock()
	return p.propsLocked()
}

// --- Helpers ---

func cloneVariantMap(in map[string]dbus.Variant) map[string]dbus.Variant {
	out := make(map[string]dbus.Variant, len(in))
	for k, v := range in {
		out[k] = v
	}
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
	if sec, ok := settings["802-11-wireless-security"]; ok {
		if v, has := sec["psk"]; has {
			if psk, isStr := v.Value().(string); isStr && psk != "" {
				if secrets["802-11-wireless-security"] == nil {
					secrets["802-11-wireless-security"] = make(map[string]dbus.Variant)
				}
				secrets["802-11-wireless-security"]["psk"] = dbus.MakeVariant(psk)
			}
		}
	}
	if sec, ok := settings["802-1x"]; ok {
		if v, has := sec["password"]; has {
			if pw, isStr := v.Value().(string); isStr && pw != "" {
				if secrets["802-1x"] == nil {
					secrets["802-1x"] = make(map[string]dbus.Variant)
				}
				secrets["802-1x"]["password"] = dbus.MakeVariant(pw)
			}
		}
	}
}

func nmConnSSID(settings map[string]map[string]dbus.Variant) string {
	if w, ok := settings["802-11-wireless"]; ok {
		if v, has := w["ssid"]; has {
			switch tv := v.Value().(type) {
			case []byte:
				return string(tv)
			case string:
				return tv
			}
		}
	}
	if c, ok := settings["connection"]; ok {
		if v, has := c["id"]; has {
			if s, isStr := v.Value().(string); isStr {
				return s
			}
		}
	}
	return ""
}

func nmConnMode(settings map[string]map[string]dbus.Variant) string {
	if w, ok := settings["802-11-wireless"]; ok {
		if v, has := w["mode"]; has {
			if s, isStr := v.Value().(string); isStr {
				return s
			}
		}
	}
	return "infrastructure"
}

func nmConnHidden(settings map[string]map[string]dbus.Variant) bool {
	if w, ok := settings["802-11-wireless"]; ok {
		if v, has := w["hidden"]; has {
			if b, isBool := v.Value().(bool); isBool {
				return b
			}
		}
	}
	return false
}

func nmPSKValue(m map[string]map[string]dbus.Variant) string {
	if sec, ok := m["802-11-wireless-security"]; ok {
		if v, has := sec["psk"]; has {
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
