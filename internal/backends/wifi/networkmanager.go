package wifi

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
	"conf/internal/registry"
)

const (
	nmBackendName = "networkmanager"
	nmBusName     = "org.freedesktop.NetworkManager"

	nmSecConnection       = "connection"
	nmSecWireless         = "802-11-wireless"
	nmSecWirelessSecurity = "802-11-wireless-security"
	nmSec8021x            = "802-1x"
	nmKeyType             = "type"
	nmKeySSID             = "ssid"
	nmKeyMode             = "mode"
	nmKeyMgmt             = "key-mgmt"

	nmRootPath         = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	nmSettingsPath     = dbus.ObjectPath("/org/freedesktop/NetworkManager/Settings")
	nmAgentManagerPath = dbus.ObjectPath("/org/freedesktop/NetworkManager/AgentManager")
	nmSecretAgentPath  = dbus.ObjectPath("/org/freedesktop/NetworkManager/SecretAgent")

	nmDevicePathPrefix     = "/org/freedesktop/NetworkManager/Devices/"
	nmAPPathPrefix         = "/org/freedesktop/NetworkManager/AccessPoint/"
	nmSettingsPathPrefix   = "/org/freedesktop/NetworkManager/Settings/"
	nmActiveConnPathPrefix = "/org/freedesktop/NetworkManager/ActiveConnection/"

	nmIface               = "org.freedesktop.NetworkManager"
	nmDeviceIface         = "org.freedesktop.NetworkManager.Device"
	nmDeviceWirelessIface = "org.freedesktop.NetworkManager.Device.Wireless"
	nmAPIface             = "org.freedesktop.NetworkManager.AccessPoint"
	nmSettingsIface       = "org.freedesktop.NetworkManager.Settings"
	nmConnectionIface     = "org.freedesktop.NetworkManager.Settings.Connection"
	nmActiveConnIface     = "org.freedesktop.NetworkManager.Connection.Active"
	nmAgentManagerIface   = "org.freedesktop.NetworkManager.AgentManager"
	nmSecretAgentIface    = "org.freedesktop.NetworkManager.SecretAgent"

	dbusPropertiesGetAll = "org.freedesktop.DBus.Properties.GetAll"

	nmDeviceTypeWifi     uint32 = 2
	nmDeviceStateActive  uint32 = 100
	nmDeviceStateDeact   uint32 = 110
	nmDeviceStateConfig  uint32 = 40
	nmDeviceStateSecond  uint32 = 90
	nmModeAP             uint32 = 3
	nmWifiDeviceCapAP    uint32 = 0x40
	nmActiveConnActivate uint32 = 2
	nmActiveConnDeact    uint32 = 4

	nmAPFlagsPrivacy       uint32 = 0x1
	nmAPSecKeyMgmtPSK      uint32 = 0x100
	nmAPSecKeyMgmt8021X    uint32 = 0x200
	nmAPSecKeyMgmtSAE      uint32 = 0x400
	nmAPSecKeyMgmtOWE      uint32 = 0x800
	nmAPSecKeyMgmtSuiteB   uint32 = 0x1000
	nmAPSecPairCCMP        uint32 = 0x8
	nmAPSecGroupCCMP       uint32 = 0x80
	nmAPSecPairTKIP        uint32 = 0x4
	nmAPSecGroupTKIP       uint32 = 0x40
	nmCallTimeout                 = 5 * time.Second
	nmCloseTimeout                = 2 * time.Second
	nmScanWindow                  = 15 * time.Second
	nmActivationPollPeriod        = 150 * time.Millisecond
)

// NetworkManagerFactory returns the registry factory for the native NetworkManager D-Bus backend.
func NetworkManagerFactory() registry.Factory[domain.Wifi] {
	return registry.Factory[domain.Wifi]{
		Name:     nmBackendName,
		Priority: 120,
		Probe: func() registry.ProbeResult {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return registry.Fail("NetworkManager D-Bus unavailable: " + formatNMError(err).Error())
			}
			defer func() { _ = conn.Close() }()

			ctx, cancel := context.WithTimeout(context.Background(), nmCallTimeout)
			defer cancel()

			var devPaths []dbus.ObjectPath
			if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
				ctx, nmIface+".GetDevices", 0,
			).Store(&devPaths); err != nil {
				return registry.Fail("NetworkManager D-Bus unavailable: " + formatNMError(err).Error())
			}

			count := 0
			for _, p := range devPaths {
				var props map[string]dbus.Variant
				if err := conn.Object(nmBusName, p).CallWithContext(
					ctx, dbusPropertiesGetAll, 0, nmDeviceIface,
				).Store(&props); err != nil {
					continue
				}
				if variantUint32(props, "DeviceType") != nmDeviceTypeWifi {
					continue
				}
				if managed := variantBoolPtr(props, "Managed"); managed != nil && !*managed {
					continue
				}
				count++
			}
			if count == 0 {
				return registry.Fail("NetworkManager D-Bus reachable, no managed Wi-Fi devices found")
			}
			return registry.OK(fmt.Sprintf("NetworkManager D-Bus (%d device(s))", count))
		},
		New: func() (domain.Wifi, error) {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return nil, fmt.Errorf("connect system dbus: %w", err)
			}
			return newNMBackend(conn), nil
		},
	}
}

func newNMBackend(conn *dbus.Conn) *nmBackend {
	return &nmBackend{
		conn:         conn,
		apMeta:       make(map[string]nmCachedAP),
		apModeIntent: make(map[string]bool),
		scanUntil:    make(map[string]time.Time),
		lastScanAt:   make(map[string]int64),
		activeAPConn: make(map[string]dbus.ObjectPath),
		pendingConns: make(map[string]struct{}),
	}
}

type nmCachedAP struct {
	devicePath string
	ifaceName  string
	ssid       string
	secType    domain.WifiNetworkType
	flags      uint32
	wpaFlags   uint32
	rsnFlags   uint32
}

type nmSavedProfile struct {
	path              string
	ssid              string
	interfaceName     string
	secType           domain.WifiNetworkType
	hidden            bool
	autoConnect       bool
	timestamp         uint64
	lastConnectedTime string
	mode              string
}

type nmAPSnapshot struct {
	path     string
	ssid     string
	bssid    string
	freqMHz  uint32
	strength byte
	flags    uint32
	wpaFlags uint32
	rsnFlags uint32
	secType  domain.WifiNetworkType
	secLabel string
	active   bool
}

type nmBackend struct {
	mu           sync.Mutex
	conn         *dbus.Conn
	closed       bool
	agentStop    func()
	watchStop    func()
	apMeta       map[string]nmCachedAP
	apModeIntent map[string]bool
	scanUntil    map[string]time.Time
	lastScanAt   map[string]int64
	activeAPConn map[string]dbus.ObjectPath
	pendingConns map[string]struct{}
}

var (
	_ domain.Wifi                    = (*nmBackend)(nil)
	_ domain.WifiManager             = (*nmBackend)(nil)
	_ domain.WifiPassphraseConnector = (*nmBackend)(nil)
	_ domain.WifiAgentHost           = (*nmBackend)(nil)
	_ domain.WifiWatcher             = (*nmBackend)(nil)
	_ domain.WifiCloser              = (*nmBackend)(nil)
)

func (b *nmBackend) getConn() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.conn == nil {
		return nil, errors.New("networkmanager backend is closed")
	}
	return b.conn, nil
}

func (b *nmBackend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	stop := b.agentStop
	b.agentStop = nil
	watchStop := b.watchStop
	b.watchStop = nil
	conn := b.conn
	b.conn = nil
	b.mu.Unlock()

	if watchStop != nil {
		watchStop()
	}
	if stop != nil {
		stop()
	}
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (b *nmBackend) readWirelessPower(ctx context.Context, conn *dbus.Conn) (bool, error) {
	var props map[string]dbus.Variant
	if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, dbusPropertiesGetAll, 0, nmIface,
	).Store(&props); err != nil {
		return false, formatNMError(err)
	}
	enabled := variantBool(props, "WirelessEnabled")
	hwEnabled := true
	if p := variantBoolPtr(props, "WirelessHardwareEnabled"); p != nil {
		hwEnabled = *p
	}
	return enabled && hwEnabled, nil
}

func (b *nmBackend) Status() (domain.WifiStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nmCallTimeout)
	defer cancel()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		return domain.WifiStatus{}, err
	}
	if len(devices) == 0 {
		return domain.WifiStatus{}, errors.New("no managed Wi-Fi devices found")
	}
	d := devices[0]
	return domain.WifiStatus{
		Backend: nmBackendName,
		Device:  d.Name,
		Address: d.Address,
		Mode:    string(d.Mode),
		Powered: d.Powered,
	}, nil
}

func (b *nmBackend) SetPower(mode string) (domain.WifiStatus, error) {
	parsed, err := domain.ParseSwitchMode(mode, "wifi power")
	if err != nil {
		return domain.WifiStatus{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), nmCallTimeout)
	defer cancel()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		return domain.WifiStatus{}, err
	}
	if len(devices) == 0 {
		return domain.WifiStatus{}, errors.New("no managed Wi-Fi devices found")
	}
	d := devices[0]

	var on bool
	switch parsed {
	case domain.SwitchOn:
		on = true
	case domain.SwitchOff:
		on = false
	case domain.SwitchToggle:
		on = !d.Powered
	}

	if err := b.SetDevicePower(ctx, d.Path, on); err != nil {
		return domain.WifiStatus{}, err
	}
	return b.Status()
}

func (b *nmBackend) SetDevicePower(ctx context.Context, devicePath string, on bool) error {
	if _, err := validateNMDevicePath(devicePath); err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatNMError(conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, dbusPropertiesSet, 0, nmIface, "WirelessEnabled", dbus.MakeVariant(on),
	).Err)
}

func (b *nmBackend) ListDevices(ctx context.Context) ([]domain.WifiDevice, error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, err
	}

	powered, err := b.readWirelessPower(ctx, conn)
	if err != nil {
		return nil, err
	}

	var devPaths []dbus.ObjectPath
	if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, nmIface+".GetDevices", 0,
	).Store(&devPaths); err != nil {
		return nil, formatNMError(err)
	}

	profiles, _ := b.listSavedProfiles(ctx, conn)
	newAPMeta := make(map[string]nmCachedAP)
	devices := make([]domain.WifiDevice, 0, len(devPaths))

	for _, devPath := range devPaths {
		var devProps map[string]dbus.Variant
		if err := conn.Object(nmBusName, devPath).CallWithContext(
			ctx, dbusPropertiesGetAll, 0, nmDeviceIface,
		).Store(&devProps); err != nil {
			continue
		}
		if variantUint32(devProps, "DeviceType") != nmDeviceTypeWifi {
			continue
		}
		if managed := variantBoolPtr(devProps, "Managed"); managed != nil && !*managed {
			continue
		}

		var wProps map[string]dbus.Variant
		if err := conn.Object(nmBusName, devPath).CallWithContext(
			ctx, dbusPropertiesGetAll, 0, nmDeviceWirelessIface,
		).Store(&wProps); err != nil {
			wProps = map[string]dbus.Variant{}
		}

		devPathStr := string(devPath)
		ifaceName := variantString(devProps, "Interface")
		driver := variantString(devProps, "Driver")
		hwAddr := variantString(wProps, "HwAddress")
		if hwAddr == "" {
			hwAddr = variantString(wProps, "PermHwAddress")
		}
		state := variantUint32(devProps, "State")
		wirelessMode := variantUint32(wProps, "Mode")
		wirelessCaps := variantUint32(wProps, "WirelessCapabilities")
		activeAPPath := variantString(wProps, "ActiveAccessPoint")
		if activeAPPath == "/" {
			activeAPPath = ""
		}
		lastScan := variantInt64(wProps, "LastScan")

		supportedModes := []string{"station"}
		if wirelessCaps&nmWifiDeviceCapAP != 0 {
			supportedModes = append(supportedModes, "ap")
		}

		dev := domain.WifiDevice{
			Path:    devPathStr,
			Name:    ifaceName,
			Address: hwAddr,
			Powered: powered,
			Adapter: domain.WifiAdapter{
				Path:           devPathStr,
				Name:           ifaceName,
				Model:          driver,
				SupportedModes: supportedModes,
				Powered:        powered,
			},
		}

		b.mu.Lock()
		apIntent := b.apModeIntent[devPathStr]
		b.mu.Unlock()

		if wirelessMode == nmModeAP {
			dev.Mode = domain.WifiModeAP
			ap := &domain.WifiAccessPoint{
				Started:          true,
				PairwiseCiphers:  []string{},
				ConnectedDevices: []string{},
			}
			if activeAPPath != "" {
				if snap, ok := readNMAPSnapshot(ctx, conn, dbus.ObjectPath(activeAPPath), true); ok {
					ap.Name = snap.ssid
					ap.FrequencyMHz = snap.freqMHz
					ap.GroupCipher = nmGroupCipher(snap.rsnFlags, snap.wpaFlags)
					ap.PairwiseCiphers = nmPairwiseCiphers(snap.rsnFlags, snap.wpaFlags)
				}
			}
			dev.AP = ap
			devices = append(devices, dev)
			continue
		}

		if apIntent {
			dev.Mode = domain.WifiModeAP
			dev.AP = &domain.WifiAccessPoint{
				Started:          false,
				PairwiseCiphers:  []string{},
				ConnectedDevices: []string{},
			}
			devices = append(devices, dev)
			continue
		}

		dev.Mode = domain.WifiModeStation
		scanning := b.updateScanningState(devPathStr, lastScan, time.Now())
		st := &domain.WifiStation{
			State:                    nmDeviceStateString(state),
			Scanning:                 scanning,
			KnownNetworks:            []domain.WifiNetwork{},
			UnavailableKnownNetworks: []domain.WifiKnownNetwork{},
			NewNetworks:              []domain.WifiNetwork{},
			HiddenNetworks:           []domain.WifiHiddenNetwork{},
		}

		if powered {
			apPaths := listDeviceAPPaths(ctx, conn, devPath, wProps)
			aps := make([]nmAPSnapshot, 0, len(apPaths))
			var activeSnap *nmAPSnapshot
			for _, apPath := range apPaths {
				isActive := activeAPPath != "" && string(apPath) == activeAPPath
				snap, ok := readNMAPSnapshot(ctx, conn, apPath, isActive)
				if !ok {
					continue
				}
				if snap.ssid != "" {
					newAPMeta[snap.path] = nmCachedAP{
						devicePath: devPathStr,
						ifaceName:  ifaceName,
						ssid:       snap.ssid,
						secType:    snap.secType,
						flags:      snap.flags,
						wpaFlags:   snap.wpaFlags,
						rsnFlags:   snap.rsnFlags,
					}
				}
				aps = append(aps, snap)
				if isActive {
					sCopy := snap
					activeSnap = &sCopy
				}
			}

			devProfiles := compatibleProfilesForInterface(profiles, ifaceName)
			known, unavail, newNets, hidden := classifyNMAPsAndProfiles(aps, devProfiles, state == nmDeviceStateActive)
			st.KnownNetworks = known
			st.UnavailableKnownNetworks = unavail
			st.NewNetworks = newNets
			st.HiddenNetworks = hidden

			if state == nmDeviceStateActive && activeSnap != nil {
				st.ConnectedNetworkPath = activeSnap.path
				st.ConnectedNetworkName = activeSnap.ssid
				st.Diagnostic = &domain.WifiStationDiagnostic{
					ConnectedBSS: activeSnap.bssid,
					FrequencyMHz: activeSnap.freqMHz,
					Channel:      wifiFreqToChannel(activeSnap.freqMHz),
					Security:     activeSnap.secLabel,
					RSSI:         int16(activeSnap.strength)/2 - 100,
				}
			}
		} else {
			st.UnavailableKnownNetworks = unavailableFromProfiles(compatibleProfilesForInterface(profiles, ifaceName))
		}

		dev.Station = st
		devices = append(devices, dev)
	}

	sort.Slice(devices, func(i, j int) bool {
		return devices[i].Name < devices[j].Name
	})

	b.mu.Lock()
	b.apMeta = newAPMeta
	b.mu.Unlock()

	return devices, nil
}

func (b *nmBackend) updateScanningState(devPath string, lastScan int64, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.scanUntil[devPath]
	if !ok {
		b.lastScanAt[devPath] = lastScan
		return false
	}
	prevScan := b.lastScanAt[devPath]
	if (lastScan > 0 && lastScan > prevScan) || !now.Before(until) {
		delete(b.scanUntil, devPath)
		if lastScan > 0 {
			b.lastScanAt[devPath] = lastScan
		}
		return false
	}
	return true
}

func listDeviceAPPaths(ctx context.Context, conn *dbus.Conn, devPath dbus.ObjectPath, wProps map[string]dbus.Variant) []dbus.ObjectPath {
	var paths []dbus.ObjectPath
	if err := conn.Object(nmBusName, devPath).CallWithContext(
		ctx, nmDeviceWirelessIface+".GetAllAccessPoints", 0,
	).Store(&paths); err == nil {
		return paths
	}
	if v, ok := wProps["AccessPoints"]; ok {
		if ps, ok := v.Value().([]dbus.ObjectPath); ok {
			return ps
		}
	}
	return nil
}

func readNMAPSnapshot(ctx context.Context, conn *dbus.Conn, apPath dbus.ObjectPath, isActive bool) (nmAPSnapshot, bool) {
	var props map[string]dbus.Variant
	if err := conn.Object(nmBusName, apPath).CallWithContext(
		ctx, dbusPropertiesGetAll, 0, nmAPIface,
	).Store(&props); err != nil {
		return nmAPSnapshot{}, false
	}
	flags := variantUint32(props, "Flags")
	wpaFlags := variantUint32(props, "WpaFlags")
	rsnFlags := variantUint32(props, "RsnFlags")
	secType, secLabel := classifyNMSecurity(flags, wpaFlags, rsnFlags)

	return nmAPSnapshot{
		path:     string(apPath),
		ssid:     decodeNMSSID(variantBytes(props, "Ssid")),
		bssid:    variantString(props, "HwAddress"),
		freqMHz:  variantUint32(props, "Frequency"),
		strength: variantByte(props, "Strength"),
		flags:    flags,
		wpaFlags: wpaFlags,
		rsnFlags: rsnFlags,
		secType:  secType,
		secLabel: secLabel,
		active:   isActive,
	}, true
}

func (b *nmBackend) listSavedProfiles(ctx context.Context, conn *dbus.Conn) ([]nmSavedProfile, error) {
	var connPaths []dbus.ObjectPath
	if err := conn.Object(nmBusName, nmSettingsPath).CallWithContext(
		ctx, nmSettingsIface+".ListConnections", 0,
	).Store(&connPaths); err != nil {
		return nil, formatNMError(err)
	}

	profiles := make([]nmSavedProfile, 0, len(connPaths))
	for _, p := range connPaths {
		if b.isPendingConn(string(p)) {
			continue
		}
		var settings map[string]map[string]dbus.Variant
		if err := conn.Object(nmBusName, p).CallWithContext(
			ctx, nmConnectionIface+".GetSettings", 0,
		).Store(&settings); err != nil {
			continue
		}
		prof, ok := parseNMSavedProfile(string(p), settings)
		if !ok {
			continue
		}
		profiles = append(profiles, prof)
	}
	return profiles, nil
}

func parseNMSavedProfile(path string, settings map[string]map[string]dbus.Variant) (nmSavedProfile, bool) {
	connSec := settings[nmSecConnection]
	if variantString(connSec, nmKeyType) != nmSecWireless {
		return nmSavedProfile{}, false
	}
	wifiSec := settings[nmSecWireless]
	mode := variantString(wifiSec, nmKeyMode)
	if mode == "ap" {
		return nmSavedProfile{}, false
	}
	ssid := decodeNMSSID(variantBytes(wifiSec, nmKeySSID))
	if ssid == "" {
		ssid = variantString(connSec, "id")
	}
	if ssid == "" {
		return nmSavedProfile{}, false
	}

	autoConnect := true
	if ptr := variantBoolPtr(connSec, "autoconnect"); ptr != nil {
		autoConnect = *ptr
	}

	var lastConnected string
	ts := variantUint64(connSec, "timestamp")
	if ts > 0 {
		lastConnected = time.Unix(int64(ts), 0).UTC().Format(time.RFC3339)
	}

	secType := nmProfileSecurityType(settings[nmSecWirelessSecurity])
	return nmSavedProfile{
		path:              path,
		ssid:              ssid,
		interfaceName:     strings.TrimSpace(variantString(connSec, "interface-name")),
		secType:           secType,
		hidden:            variantBool(wifiSec, "hidden"),
		autoConnect:       autoConnect,
		timestamp:         ts,
		lastConnectedTime: lastConnected,
		mode:              mode,
	}, true
}

func nmProfileCompatibleWithInterface(prof nmSavedProfile, ifaceName string) bool {
	return prof.interfaceName == "" || ifaceName == "" || prof.interfaceName == ifaceName
}

func betterNMProfile(candidate, current nmSavedProfile, ifaceName string) bool {
	if ifaceName != "" {
		candExact := candidate.interfaceName == ifaceName
		curExact := current.interfaceName == ifaceName
		if candExact != curExact {
			return candExact
		}
	}
	return candidate.timestamp > current.timestamp
}

// compatibleProfilesForInterface filters profiles to those usable on ifaceName
// and keeps the single best profile per SSID (preferring exact interface-name
// matches over unbound profiles, then the most recent timestamp).
func compatibleProfilesForInterface(profiles []nmSavedProfile, ifaceName string) []nmSavedProfile {
	bestIdx := make(map[string]int, len(profiles))
	out := make([]nmSavedProfile, 0, len(profiles))
	for _, prof := range profiles {
		if !nmProfileCompatibleWithInterface(prof, ifaceName) {
			continue
		}
		if idx, exists := bestIdx[prof.ssid]; exists {
			if betterNMProfile(prof, out[idx], ifaceName) {
				out[idx] = prof
			}
			continue
		}
		bestIdx[prof.ssid] = len(out)
		out = append(out, prof)
	}
	return out
}

func nmProfileSecurityType(sec map[string]dbus.Variant) domain.WifiNetworkType {
	if len(sec) == 0 {
		return domain.WifiNetworkOpen
	}
	switch strings.ToLower(strings.TrimSpace(variantString(sec, nmKeyMgmt))) {
	case "wpa-eap", "wpa-eap-suite-b-192":
		return domain.WifiNetworkEAP
	case "wpa-psk", "sae":
		return domain.WifiNetworkPSK
	case "none":
		return domain.WifiNetworkWEP
	default:
		return domain.WifiNetworkOpen
	}
}

func classifyNMAPsAndProfiles(
	aps []nmAPSnapshot,
	profiles []nmSavedProfile,
	deviceConnected bool,
) (known []domain.WifiNetwork, unavail []domain.WifiKnownNetwork, newNets []domain.WifiNetwork, hidden []domain.WifiHiddenNetwork) {
	known = []domain.WifiNetwork{}
	unavail = []domain.WifiKnownNetwork{}
	newNets = []domain.WifiNetwork{}
	hidden = []domain.WifiHiddenNetwork{}

	bestBySSID := make(map[string]nmAPSnapshot, len(aps))
	for _, ap := range aps {
		if ap.ssid == "" {
			hidden = append(hidden, domain.WifiHiddenNetwork{
				Address:        ap.bssid,
				SignalStrength: nmStrengthToSignal(ap.strength),
				Type:           ap.secType,
			})
			continue
		}
		cur, exists := bestBySSID[ap.ssid]
		if !exists || (ap.active && !cur.active) || (!cur.active && ap.active == cur.active && ap.strength > cur.strength) {
			bestBySSID[ap.ssid] = ap
		}
	}

	profileBySSID := make(map[string]nmSavedProfile, len(profiles))
	for _, prof := range profiles {
		if _, exists := profileBySSID[prof.ssid]; !exists {
			profileBySSID[prof.ssid] = prof
		}
	}

	seenProfiles := make(map[string]struct{}, len(bestBySSID))
	for ssid, ap := range bestBySSID {
		netObj := domain.WifiNetwork{
			Path:           ap.path,
			Name:           ap.ssid,
			Type:           ap.secType,
			Connected:      deviceConnected && ap.active,
			SignalStrength: nmStrengthToSignal(ap.strength),
		}
		if prof, ok := profileBySSID[ssid]; ok {
			kn := &domain.WifiKnownNetwork{
				Path:              prof.path,
				Name:              prof.ssid,
				Type:              prof.secType,
				Hidden:            prof.hidden,
				AutoConnect:       prof.autoConnect,
				LastConnectedTime: prof.lastConnectedTime,
			}
			netObj.Known = kn
			known = append(known, netObj)
			seenProfiles[ssid] = struct{}{}
		} else {
			newNets = append(newNets, netObj)
		}
	}

	for ssid, prof := range profileBySSID {
		if _, ok := seenProfiles[ssid]; ok {
			continue
		}
		unavail = append(unavail, domain.WifiKnownNetwork{
			Path:              prof.path,
			Name:              prof.ssid,
			Type:              prof.secType,
			Hidden:            prof.hidden,
			AutoConnect:       prof.autoConnect,
			LastConnectedTime: prof.lastConnectedTime,
		})
	}

	sort.Slice(known, func(i, j int) bool {
		if known[i].Connected != known[j].Connected {
			return known[i].Connected
		}
		if known[i].SignalStrength != known[j].SignalStrength {
			return known[i].SignalStrength > known[j].SignalStrength
		}
		return known[i].Name < known[j].Name
	})
	sort.Slice(newNets, func(i, j int) bool {
		if newNets[i].SignalStrength != newNets[j].SignalStrength {
			return newNets[i].SignalStrength > newNets[j].SignalStrength
		}
		return newNets[i].Name < newNets[j].Name
	})
	sort.Slice(unavail, func(i, j int) bool {
		return unavail[i].Name < unavail[j].Name
	})
	return known, unavail, newNets, hidden
}

func unavailableFromProfiles(profiles []nmSavedProfile) []domain.WifiKnownNetwork {
	out := make([]domain.WifiKnownNetwork, 0, len(profiles))
	seen := make(map[string]struct{}, len(profiles))
	for _, prof := range profiles {
		if _, ok := seen[prof.ssid]; ok {
			continue
		}
		seen[prof.ssid] = struct{}{}
		out = append(out, domain.WifiKnownNetwork{
			Path:              prof.path,
			Name:              prof.ssid,
			Type:              prof.secType,
			Hidden:            prof.hidden,
			AutoConnect:       prof.autoConnect,
			LastConnectedTime: prof.lastConnectedTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

func (b *nmBackend) ScanStation(ctx context.Context, devicePath string) error {
	p, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	var lastScan int64
	var v dbus.Variant
	if err := conn.Object(nmBusName, p).CallWithContext(
		ctx, dbusPropertiesGet, 0, nmDeviceWirelessIface, "LastScan",
	).Store(&v); err == nil {
		if n, ok := v.Value().(int64); ok {
			lastScan = n
		}
	}
	if err := conn.Object(nmBusName, p).CallWithContext(
		ctx, nmDeviceWirelessIface+".RequestScan", 0, map[string]dbus.Variant{},
	).Err; err != nil {
		return formatNMError(err)
	}
	b.mu.Lock()
	b.lastScanAt[devicePath] = lastScan
	b.scanUntil[devicePath] = time.Now().Add(nmScanWindow)
	b.mu.Unlock()
	return nil
}

func (b *nmBackend) findAPInfo(ctx context.Context, conn *dbus.Conn, apPath dbus.ObjectPath) (nmCachedAP, error) {
	b.mu.Lock()
	info, ok := b.apMeta[string(apPath)]
	b.mu.Unlock()
	if ok && info.devicePath != "" && info.ssid != "" {
		return info, nil
	}

	var devPaths []dbus.ObjectPath
	if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, nmIface+".GetDevices", 0,
	).Store(&devPaths); err != nil {
		return nmCachedAP{}, formatNMError(err)
	}
	target := string(apPath)
	for _, devPath := range devPaths {
		var devProps map[string]dbus.Variant
		if err := conn.Object(nmBusName, devPath).CallWithContext(
			ctx, dbusPropertiesGetAll, 0, nmDeviceIface,
		).Store(&devProps); err != nil {
			continue
		}
		if variantUint32(devProps, "DeviceType") != nmDeviceTypeWifi {
			continue
		}
		for _, p := range listDeviceAPPaths(ctx, conn, devPath, nil) {
			if string(p) != target {
				continue
			}
			snap, ok := readNMAPSnapshot(ctx, conn, p, false)
			if !ok {
				break
			}
			return nmCachedAP{
				devicePath: string(devPath),
				ifaceName:  variantString(devProps, "Interface"),
				ssid:       snap.ssid,
				secType:    snap.secType,
				flags:      snap.flags,
				wpaFlags:   snap.wpaFlags,
				rsnFlags:   snap.rsnFlags,
			}, nil
		}
	}
	return nmCachedAP{}, fmt.Errorf("access point not found: %s", apPath)
}

func (b *nmBackend) readNMDeviceInterface(ctx context.Context, conn *dbus.Conn, devPath dbus.ObjectPath) string {
	var v dbus.Variant
	if err := conn.Object(nmBusName, devPath).CallWithContext(
		ctx, dbusPropertiesGet, 0, nmDeviceIface, "Interface",
	).Store(&v); err != nil {
		return ""
	}
	if s, ok := v.Value().(string); ok {
		return s
	}
	return ""
}

func (b *nmBackend) findSavedConnectionBySSID(ctx context.Context, conn *dbus.Conn, ssid string) (dbus.ObjectPath, bool) {
	return b.findSavedConnectionBySSIDForDevice(ctx, conn, ssid, "")
}

func (b *nmBackend) findSavedConnectionBySSIDForDevice(ctx context.Context, conn *dbus.Conn, ssid, ifaceName string) (dbus.ObjectPath, bool) {
	profiles, err := b.listSavedProfiles(ctx, conn)
	if err != nil {
		return "", false
	}
	var best nmSavedProfile
	found := false
	for _, prof := range compatibleProfilesForInterface(profiles, ifaceName) {
		if prof.ssid == ssid {
			best = prof
			found = true
			break
		}
	}
	if !found {
		return "", false
	}
	return dbus.ObjectPath(best.path), true
}

func (b *nmBackend) waitForActiveConnection(ctx context.Context, conn *dbus.Conn, acPath dbus.ObjectPath) error {
	if acPath == "" || acPath == "/" {
		return errors.New("networkmanager returned empty active connection path")
	}
	ticker := time.NewTicker(nmActivationPollPeriod)
	defer ticker.Stop()

	for {
		var v dbus.Variant
		if err := conn.Object(nmBusName, acPath).CallWithContext(
			ctx, dbusPropertiesGet, 0, nmActiveConnIface, "State",
		).Store(&v); err != nil {
			if isNMObjectMissingError(err) {
				return errors.New("connection failed: check passphrase or signal and try again")
			}
			return formatNMError(err)
		}
		state, _ := v.Value().(uint32)
		switch state {
		case nmActiveConnActivate:
			return nil
		case nmActiveConnDeact:
			return errors.New("connection failed or deactivated")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (b *nmBackend) ConnectNetwork(ctx context.Context, networkPath string) error {
	return b.connectNetwork(ctx, networkPath, "")
}

func (b *nmBackend) ConnectNetworkWithPassphrase(ctx context.Context, networkPath, passphrase string) error {
	return b.connectNetwork(ctx, networkPath, passphrase)
}

func (b *nmBackend) connectNetwork(ctx context.Context, networkPath, passphrase string) error {
	apPath, err := validateNMAPPath(networkPath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	info, err := b.findAPInfo(ctx, conn, apPath)
	if err != nil {
		return err
	}
	devPath := dbus.ObjectPath(info.devicePath)

	var activeConnPath dbus.ObjectPath
	if savedPath, ok := b.findSavedConnectionBySSIDForDevice(ctx, conn, info.ssid, info.ifaceName); ok {
		if passphrase != "" && info.secType == domain.WifiNetworkPSK {
			if err := b.updateConnectionPSK(ctx, conn, savedPath, passphrase); err != nil {
				return err
			}
		}
		if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
			ctx, nmIface+".ActivateConnection", 0, savedPath, devPath, apPath,
		).Store(&activeConnPath); err != nil {
			return formatNMError(err)
		}
		return b.waitForActiveConnection(ctx, conn, activeConnPath)
	}

	settings := buildMinimalConnectionSettings(info.ssid, info.secType, false, passphrase)
	return b.activateNewConnection(ctx, conn, settings, devPath, apPath)
}

func (b *nmBackend) addPendingConn(path dbus.ObjectPath) {
	if path == "" || path == "/" {
		return
	}
	b.mu.Lock()
	if b.pendingConns == nil {
		b.pendingConns = make(map[string]struct{})
	}
	b.pendingConns[string(path)] = struct{}{}
	b.mu.Unlock()
}

func (b *nmBackend) removePendingConn(path dbus.ObjectPath) {
	if path == "" || path == "/" {
		return
	}
	b.mu.Lock()
	delete(b.pendingConns, string(path))
	b.mu.Unlock()
}

func (b *nmBackend) isPendingConn(path string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.pendingConns[path]
	return ok
}

func (b *nmBackend) activateNewConnection(
	ctx context.Context,
	conn *dbus.Conn,
	settings map[string]map[string]dbus.Variant,
	devPath dbus.ObjectPath,
	apPath dbus.ObjectPath,
) error {
	var newConnPath dbus.ObjectPath
	var activeConnPath dbus.ObjectPath
	if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, nmIface+".AddAndActivateConnection", 0, settings, devPath, apPath,
	).Store(&newConnPath, &activeConnPath); err != nil {
		return formatNMError(err)
	}
	b.addPendingConn(newConnPath)
	defer b.removePendingConn(newConnPath)

	if err := b.waitForActiveConnection(ctx, conn, activeConnPath); err != nil {
		b.deleteConnectionBestEffort(ctx, conn, newConnPath)
		return err
	}
	return nil
}

func (b *nmBackend) deleteConnectionBestEffort(ctx context.Context, conn *dbus.Conn, connPath dbus.ObjectPath) {
	if connPath == "" || connPath == "/" {
		return
	}
	delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nmCallTimeout)
	defer cancel()
	_ = conn.Object(nmBusName, connPath).CallWithContext(
		delCtx, nmConnectionIface+".Delete", 0,
	).Err
}

func (b *nmBackend) updateConnectionPSK(ctx context.Context, conn *dbus.Conn, connPath dbus.ObjectPath, passphrase string) error {
	var settings map[string]map[string]dbus.Variant
	if err := conn.Object(nmBusName, connPath).CallWithContext(
		ctx, nmConnectionIface+".GetSettings", 0,
	).Store(&settings); err != nil {
		return formatNMError(err)
	}
	mergeConnectionPSK(settings, passphrase)
	return formatNMError(conn.Object(nmBusName, connPath).CallWithContext(
		ctx, nmConnectionIface+".Update", 0, settings,
	).Err)
}

func mergeConnectionPSK(settings map[string]map[string]dbus.Variant, passphrase string) {
	if settings[nmSecWirelessSecurity] == nil {
		settings[nmSecWirelessSecurity] = make(map[string]dbus.Variant)
	}
	sec := settings[nmSecWirelessSecurity]
	if strings.TrimSpace(variantString(sec, nmKeyMgmt)) == "" {
		sec[nmKeyMgmt] = dbus.MakeVariant("wpa-psk")
	}
	sec["psk"] = dbus.MakeVariant(passphrase)
}

func buildMinimalConnectionSettings(ssid string, secType domain.WifiNetworkType, hidden bool, passphrase string) map[string]map[string]dbus.Variant {
	settings := map[string]map[string]dbus.Variant{
		nmSecConnection: {
			"id":      dbus.MakeVariant(ssid),
			nmKeyType: dbus.MakeVariant(nmSecWireless),
		},
		nmSecWireless: {
			nmKeySSID: dbus.MakeVariant([]byte(ssid)),
			nmKeyMode: dbus.MakeVariant("infrastructure"),
		},
	}
	if hidden {
		settings[nmSecWireless]["hidden"] = dbus.MakeVariant(true)
	}
	switch secType {
	case domain.WifiNetworkPSK:
		sec := map[string]dbus.Variant{
			nmKeyMgmt: dbus.MakeVariant("wpa-psk"),
		}
		if passphrase != "" {
			sec["psk"] = dbus.MakeVariant(passphrase)
		}
		settings[nmSecWirelessSecurity] = sec
	case domain.WifiNetworkWEP:
		settings[nmSecWirelessSecurity] = map[string]dbus.Variant{
			nmKeyMgmt: dbus.MakeVariant("none"),
		}
	}
	return settings
}

func (b *nmBackend) DisconnectStation(ctx context.Context, devicePath string) error {
	p, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatNMError(conn.Object(nmBusName, p).CallWithContext(
		ctx, nmDeviceIface+".Disconnect", 0,
	).Err)
}

func (b *nmBackend) ConnectHiddenNetwork(ctx context.Context, devicePath, ssid string) error {
	devPath, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ssid) == "" {
		return errors.New("SSID cannot be empty")
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	ifaceName := b.readNMDeviceInterface(ctx, conn, devPath)
	var activeConnPath dbus.ObjectPath
	if savedPath, ok := b.findSavedConnectionBySSIDForDevice(ctx, conn, ssid, ifaceName); ok {
		if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
			ctx, nmIface+".ActivateConnection", 0, savedPath, devPath, dbus.ObjectPath("/"),
		).Store(&activeConnPath); err != nil {
			return formatNMError(err)
		}
		return b.waitForActiveConnection(ctx, conn, activeConnPath)
	}

	settings := buildMinimalConnectionSettings(ssid, domain.WifiNetworkOpen, true, "")
	return b.activateNewConnection(ctx, conn, settings, devPath, dbus.ObjectPath("/"))
}

func (b *nmBackend) ForgetKnownNetwork(ctx context.Context, knownPath string) error {
	p, err := validateNMSettingsPath(knownPath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatNMError(conn.Object(nmBusName, p).CallWithContext(
		ctx, nmConnectionIface+".Delete", 0,
	).Err)
}

func (b *nmBackend) SetKnownNetworkAutoConnect(ctx context.Context, knownPath string, autoConnect bool) error {
	p, err := validateNMSettingsPath(knownPath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	var settings map[string]map[string]dbus.Variant
	if err := conn.Object(nmBusName, p).CallWithContext(
		ctx, nmConnectionIface+".GetSettings", 0,
	).Store(&settings); err != nil {
		return formatNMError(err)
	}
	if settings[nmSecConnection] == nil {
		settings[nmSecConnection] = make(map[string]dbus.Variant)
	}
	settings[nmSecConnection]["autoconnect"] = dbus.MakeVariant(autoConnect)

	return formatNMError(conn.Object(nmBusName, p).CallWithContext(
		ctx, nmConnectionIface+".Update", 0, settings,
	).Err)
}

func (b *nmBackend) ReadNetworkPassphrase(ctx context.Context, ssid string) (string, error) {
	if ssid == "" {
		return "", errors.New("SSID cannot be empty")
	}
	conn, err := b.getConn()
	if err != nil {
		return "", err
	}
	savedPath, ok := b.findSavedConnectionBySSID(ctx, conn, ssid)
	if !ok {
		return "", fmt.Errorf("saved network profile not found for %q", ssid)
	}
	var secrets map[string]map[string]dbus.Variant
	if err := conn.Object(nmBusName, savedPath).CallWithContext(
		ctx, nmConnectionIface+".GetSecrets", 0, nmSecWirelessSecurity,
	).Store(&secrets); err != nil {
		return "", formatNMError(err)
	}
	psk := variantString(secrets[nmSecWirelessSecurity], "psk")
	if psk == "" {
		return "", fmt.Errorf("no passphrase found for %q", ssid)
	}
	return psk, nil
}

func (b *nmBackend) SetDeviceMode(ctx context.Context, devicePath string, mode domain.WifiMode) error {
	devPath, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	if mode != domain.WifiModeStation && mode != domain.WifiModeAP {
		return fmt.Errorf("unsupported wifi mode: %q", mode)
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	var wProps map[string]dbus.Variant
	_ = conn.Object(nmBusName, devPath).CallWithContext(
		ctx, dbusPropertiesGetAll, 0, nmDeviceWirelessIface,
	).Store(&wProps)
	wirelessMode := variantUint32(wProps, "Mode")
	wirelessCaps := variantUint32(wProps, "WirelessCapabilities")

	if mode == domain.WifiModeAP {
		if wirelessCaps != 0 && wirelessCaps&nmWifiDeviceCapAP == 0 {
			return errors.New("device does not support AP mode")
		}
		if wirelessMode != nmModeAP {
			_ = conn.Object(nmBusName, devPath).CallWithContext(
				ctx, nmDeviceIface+".Disconnect", 0,
			).Err
		}
		b.mu.Lock()
		b.apModeIntent[devicePath] = true
		b.mu.Unlock()
		return nil
	}

	if wirelessMode == nmModeAP {
		_ = b.deactivateAP(ctx, conn, devicePath, devPath)
	}
	b.mu.Lock()
	b.apModeIntent[devicePath] = false
	b.mu.Unlock()
	return nil
}

func (b *nmBackend) StartAP(ctx context.Context, devicePath, ssid, passphrase string) error {
	devPath, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ssid) == "" {
		return errors.New("AP SSID cannot be empty")
	}
	if passphrase != "" && len(passphrase) < 8 {
		return errors.New("AP passphrase must be at least 8 characters")
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	settings := map[string]map[string]dbus.Variant{
		nmSecConnection: {
			"id":          dbus.MakeVariant(ssid),
			nmKeyType:     dbus.MakeVariant(nmSecWireless),
			"autoconnect": dbus.MakeVariant(false),
		},
		nmSecWireless: {
			nmKeySSID: dbus.MakeVariant([]byte(ssid)),
			nmKeyMode: dbus.MakeVariant("ap"),
			"band":    dbus.MakeVariant("bg"),
		},
		"ipv4": {
			"method": dbus.MakeVariant("shared"),
		},
		"ipv6": {
			"method": dbus.MakeVariant("ignore"),
		},
	}
	if passphrase != "" {
		settings[nmSecWirelessSecurity] = map[string]dbus.Variant{
			nmKeyMgmt: dbus.MakeVariant("wpa-psk"),
			"psk":     dbus.MakeVariant(passphrase),
		}
	}

	var newConnPath dbus.ObjectPath
	var activeConnPath dbus.ObjectPath
	if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
		ctx, nmIface+".AddAndActivateConnection", 0, settings, devPath, dbus.ObjectPath("/"),
	).Store(&newConnPath, &activeConnPath); err != nil {
		return formatNMError(err)
	}

	b.mu.Lock()
	b.apModeIntent[devicePath] = true
	b.activeAPConn[devicePath] = activeConnPath
	b.mu.Unlock()

	return b.waitForActiveConnection(ctx, conn, activeConnPath)
}

func (b *nmBackend) StopAP(ctx context.Context, devicePath string) error {
	devPath, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	err = b.deactivateAP(ctx, conn, devicePath, devPath)
	b.mu.Lock()
	b.apModeIntent[devicePath] = true
	b.mu.Unlock()
	return err
}

func (b *nmBackend) deactivateAP(ctx context.Context, conn *dbus.Conn, devicePath string, devPath dbus.ObjectPath) error {
	b.mu.Lock()
	acPath := b.activeAPConn[devicePath]
	delete(b.activeAPConn, devicePath)
	b.mu.Unlock()

	if acPath != "" && acPath != "/" {
		if err := conn.Object(nmBusName, nmRootPath).CallWithContext(
			ctx, nmIface+".DeactivateConnection", 0, acPath,
		).Err; err == nil {
			return nil
		}
	}
	return formatNMError(conn.Object(nmBusName, devPath).CallWithContext(
		ctx, nmDeviceIface+".Disconnect", 0,
	).Err)
}

func (b *nmBackend) ScanAP(ctx context.Context, devicePath string) error {
	devPath, err := validateNMDevicePath(devicePath)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatNMError(conn.Object(nmBusName, devPath).CallWithContext(
		ctx, nmDeviceWirelessIface+".RequestScan", 0, map[string]dbus.Variant{},
	).Err)
}

func nmStrengthToSignal(s byte) int16 {
	if s > 100 {
		s = 100
	}
	return int16(s)*50 - 10000
}

func classifyNMSecurity(flags, wpaFlags, rsnFlags uint32) (domain.WifiNetworkType, string) {
	if (wpaFlags|rsnFlags)&nmAPSecKeyMgmt8021X != 0 {
		if rsnFlags&(nmAPSecKeyMgmtSAE|nmAPSecKeyMgmtSuiteB) != 0 {
			return domain.WifiNetworkEAP, "WPA3-Enterprise"
		}
		return domain.WifiNetworkEAP, "WPA2-Enterprise"
	}
	if (wpaFlags|rsnFlags)&nmAPSecKeyMgmtSAE != 0 {
		if (wpaFlags|rsnFlags)&nmAPSecKeyMgmtPSK != 0 {
			return domain.WifiNetworkPSK, "WPA2/WPA3-Personal"
		}
		return domain.WifiNetworkPSK, "WPA3-Personal"
	}
	if (wpaFlags|rsnFlags)&nmAPSecKeyMgmtPSK != 0 {
		if rsnFlags&nmAPSecKeyMgmtPSK != 0 {
			return domain.WifiNetworkPSK, "WPA2-Personal"
		}
		return domain.WifiNetworkPSK, "WPA-Personal"
	}
	if flags&nmAPFlagsPrivacy != 0 {
		return domain.WifiNetworkWEP, "WEP"
	}
	return domain.WifiNetworkOpen, "Open"
}

func wifiFreqToChannel(freq uint32) uint16 {
	switch {
	case freq >= 2412 && freq <= 2472:
		return uint16((freq - 2407) / 5)
	case freq == 2484:
		return 14
	case freq >= 5180 && freq <= 5885:
		return uint16((freq - 5000) / 5)
	case freq >= 5955 && freq <= 7115:
		return uint16((freq - 5950) / 5)
	default:
		return 0
	}
}

func nmDeviceStateString(state uint32) string {
	switch {
	case state == nmDeviceStateActive:
		return "connected"
	case state >= nmDeviceStateConfig && state <= nmDeviceStateSecond:
		return "connecting"
	case state == nmDeviceStateDeact:
		return "disconnecting"
	default:
		return "disconnected"
	}
}

func nmGroupCipher(rsnFlags, wpaFlags uint32) string {
	combined := rsnFlags | wpaFlags
	switch {
	case combined&nmAPSecGroupCCMP != 0:
		return "CCMP"
	case combined&nmAPSecGroupTKIP != 0:
		return "TKIP"
	default:
		return ""
	}
}

func nmPairwiseCiphers(rsnFlags, wpaFlags uint32) []string {
	combined := rsnFlags | wpaFlags
	out := []string{}
	if combined&nmAPSecPairCCMP != 0 {
		out = append(out, "CCMP")
	}
	if combined&nmAPSecPairTKIP != 0 {
		out = append(out, "TKIP")
	}
	return out
}

func decodeNMSSID(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	allNull := true
	for _, b := range raw {
		if b != 0 {
			allNull = false
			break
		}
	}
	if allNull {
		return ""
	}
	return string(raw)
}

func validateNMPathWithPrefix(raw, prefix, label string) (dbus.ObjectPath, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("invalid %s path: %q", label, raw)
	}
	if !strings.HasPrefix(raw, prefix) {
		return "", fmt.Errorf("invalid %s path: %q", label, raw)
	}
	if strings.HasSuffix(raw, "/") || strings.Contains(raw, "//") || strings.Contains(raw, "..") {
		return "", fmt.Errorf("invalid %s path: %q", label, raw)
	}
	p := dbus.ObjectPath(raw)
	if !p.IsValid() {
		return "", fmt.Errorf("invalid %s path: %q", label, raw)
	}
	return p, nil
}

func validateNMDevicePath(raw string) (dbus.ObjectPath, error) {
	return validateNMPathWithPrefix(raw, nmDevicePathPrefix, "NetworkManager device")
}

func validateNMAPPath(raw string) (dbus.ObjectPath, error) {
	return validateNMPathWithPrefix(raw, nmAPPathPrefix, "NetworkManager access point")
}

func validateNMSettingsPath(raw string) (dbus.ObjectPath, error) {
	return validateNMPathWithPrefix(raw, nmSettingsPathPrefix, "NetworkManager connection")
}

func isNMObjectMissingError(err error) bool {
	if err == nil {
		return false
	}
	var derr dbus.Error
	if errors.As(err, &derr) && derr.Name == "org.freedesktop.DBus.Error.UnknownObject" {
		return true
	}
	return strings.Contains(err.Error(), "Object does not exist at path")
}

func formatNMError(err error) error {
	if err == nil {
		return nil
	}
	if derr, ok := errors.AsType[dbus.Error](err); ok {
		switch derr.Name {
		case "org.freedesktop.DBus.Error.AccessDenied",
			"org.freedesktop.NetworkManager.PermissionDenied":
			return errors.New("insufficient permissions for NetworkManager (check PolicyKit rules or run with sudo)")
		case "org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.NameHasNoOwner":
			return errors.New("NetworkManager D-Bus service is not running")
		case "org.freedesktop.DBus.Error.UnknownObject":
			return errors.New("connection failed or network is no longer available")
		case "org.freedesktop.NetworkManager.Connection.NotFound",
			"org.freedesktop.NetworkManager.Settings.InvalidConnection":
			return errors.New("connection profile not found or invalid")
		case "org.freedesktop.NetworkManager.UnknownDevice":
			return errors.New("wireless device not found")
		case "org.freedesktop.NetworkManager.Device.NotActive":
			return errors.New("device is not connected")
		case "org.freedesktop.NetworkManager.AgentManager.PermissionDenied":
			return errors.New("insufficient permissions to register NetworkManager secret agent")
		}
	}
	if strings.Contains(err.Error(), "org.freedesktop.DBus.Error.AccessDenied") ||
		strings.Contains(err.Error(), "org.freedesktop.NetworkManager.PermissionDenied") {
		return errors.New("insufficient permissions for NetworkManager (check PolicyKit rules or run with sudo)")
	}
	if strings.Contains(err.Error(), "Object does not exist at path") {
		return errors.New("connection failed or network is no longer available")
	}
	return err
}

func variantBytes(props map[string]dbus.Variant, key string) []byte {
	v, ok := props[key]
	if !ok {
		return nil
	}
	b, _ := v.Value().([]byte)
	return b
}

func variantByte(props map[string]dbus.Variant, key string) byte {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case byte:
		return val
	case uint16:
		return byte(val)
	case uint32:
		return byte(val)
	case int32:
		if val >= 0 {
			return byte(val)
		}
	}
	return 0
}

func variantUint64(props map[string]dbus.Variant, key string) uint64 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint64:
		return val
	case uint32:
		return uint64(val)
	case int64:
		if val >= 0 {
			return uint64(val)
		}
	}
	return 0
}

func variantInt64(props map[string]dbus.Variant, key string) int64 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case int64:
		return val
	case int32:
		return int64(val)
	case uint64:
		return int64(val)
	}
	return 0
}
