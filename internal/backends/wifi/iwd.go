package wifi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
	"conf/internal/registry"
)

const (
	iwdBackendName       = "iwd"
	iwdBusName           = "net.connman.iwd"
	iwdRootPath          = dbus.ObjectPath("/")
	iwdBasePath          = dbus.ObjectPath("/net/connman/iwd")
	EnvIWDStorageDir     = "CONF_IWD_STORAGE_DIR"
	defaultIWDStorageDir = "/var/lib/iwd"

	dbusObjectManagerGetManagedObjects = "org.freedesktop.DBus.ObjectManager.GetManagedObjects"
	dbusPropertiesGet                  = "org.freedesktop.DBus.Properties.Get"
	dbusPropertiesSet                  = "org.freedesktop.DBus.Properties.Set"

	iwdAdapterIface      = "net.connman.iwd.Adapter"
	iwdDeviceIface       = "net.connman.iwd.Device"
	iwdStationIface      = "net.connman.iwd.Station"
	iwdStationDiagIface  = "net.connman.iwd.StationDiagnostic"
	iwdNetworkIface      = "net.connman.iwd.Network"
	iwdKnownNetworkIface = "net.connman.iwd.KnownNetwork"
	iwdAPIface           = "net.connman.iwd.AccessPoint"
	iwdAPDiagIface       = "net.connman.iwd.AccessPointDiagnostic"
	iwdAgentManagerIface = "net.connman.iwd.AgentManager"
	iwdAgentIface        = "net.connman.iwd.Agent"

	iwdCallTimeout  = 5 * time.Second
	iwdCloseTimeout = 2 * time.Second
)

// IwdFactory returns the registry factory for the native iwd D-Bus backend.
func IwdFactory() registry.Factory[domain.Wifi] {
	return registry.Factory[domain.Wifi]{
		Name:     iwdBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return registry.Fail("iwd D-Bus unavailable: " + formatIWDError(err).Error())
			}
			defer func() { _ = conn.Close() }()

			ctx, cancel := context.WithTimeout(context.Background(), iwdCallTimeout)
			defer cancel()

			var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
			if err := conn.Object(iwdBusName, iwdRootPath).CallWithContext(
				ctx, dbusObjectManagerGetManagedObjects, 0,
			).Store(&objs); err != nil {
				return registry.Fail("iwd D-Bus unavailable: " + formatIWDError(err).Error())
			}

			snap := parseManagedObjects(objs)
			if len(snap.devices) == 0 {
				return registry.Fail("iwd D-Bus reachable, no wireless devices found")
			}
			return registry.OK(fmt.Sprintf("iwd D-Bus (%d device(s))", len(snap.devices)))
		},
		New: func() (domain.Wifi, error) {
			conn, err := dbus.ConnectSystemBus()
			if err != nil {
				return nil, fmt.Errorf("connect system dbus: %w", err)
			}
			return &iwdBackend{
				conn:       conn,
				storageDir: resolveIWDStorageDir(),
			}, nil
		},
	}
}

func resolveIWDStorageDir() string {
	if v := strings.TrimSpace(os.Getenv(EnvIWDStorageDir)); v != "" {
		return v
	}
	return defaultIWDStorageDir
}

type iwdBackend struct {
	mu         sync.Mutex
	conn       *dbus.Conn
	closed     bool
	storageDir string
	agentStop  func()
	watchStop  func()
}

var (
	_ domain.Wifi          = (*iwdBackend)(nil)
	_ domain.WifiManager   = (*iwdBackend)(nil)
	_ domain.WifiAgentHost = (*iwdBackend)(nil)
	_ domain.WifiWatcher   = (*iwdBackend)(nil)
	_ domain.WifiCloser    = (*iwdBackend)(nil)
)

func (b *iwdBackend) getConn() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.conn == nil {
		return nil, errors.New("iwd backend is closed")
	}
	return b.conn, nil
}

func (b *iwdBackend) Status() (domain.WifiStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), iwdCallTimeout)
	defer cancel()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		return domain.WifiStatus{}, err
	}
	if len(devices) == 0 {
		return domain.WifiStatus{}, errors.New("no wireless devices found")
	}
	d := devices[0]
	return domain.WifiStatus{
		Backend: iwdBackendName,
		Device:  d.Name,
		Address: d.Address,
		Mode:    string(d.Mode),
		Powered: d.Powered,
	}, nil
}

func (b *iwdBackend) SetPower(mode string) (domain.WifiStatus, error) {
	parsed, err := domain.ParseSwitchMode(mode, "wifi power")
	if err != nil {
		return domain.WifiStatus{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), iwdCallTimeout)
	defer cancel()

	devices, err := b.ListDevices(ctx)
	if err != nil {
		return domain.WifiStatus{}, err
	}
	if len(devices) == 0 {
		return domain.WifiStatus{}, errors.New("no wireless devices found")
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

type orderedNetworkEntry struct {
	Path   dbus.ObjectPath
	Signal int16
}

type hiddenAPEntry struct {
	Address string
	Signal  int16
	Type    string
}

type parsedDevice struct {
	device         domain.WifiDevice
	hasStation     bool
	hasStationDiag bool
	hasAP          bool
	hasAPDiag      bool
}

type managedSnapshot struct {
	devices       []parsedDevice
	networks      map[dbus.ObjectPath]domain.WifiNetwork
	knownNetworks map[dbus.ObjectPath]domain.WifiKnownNetwork
}

func (b *iwdBackend) ListDevices(ctx context.Context) ([]domain.WifiDevice, error) {
	conn, err := b.getConn()
	if err != nil {
		return nil, err
	}

	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := conn.Object(iwdBusName, iwdRootPath).CallWithContext(
		ctx, dbusObjectManagerGetManagedObjects, 0,
	).Store(&objs); err != nil {
		return nil, formatIWDError(err)
	}

	snap := parseManagedObjects(objs)
	out := make([]domain.WifiDevice, 0, len(snap.devices))
	for _, pd := range snap.devices {
		dev := pd.device
		if dev.Powered && pd.hasStation && dev.Station != nil {
			b.populateStation(ctx, conn, &dev, pd.hasStationDiag, snap)
		}
		if dev.Powered && pd.hasAP && dev.AP != nil {
			b.populateAP(ctx, conn, &dev, pd.hasAPDiag)
		}
		out = append(out, dev)
	}
	return out, nil
}

func (b *iwdBackend) populateStation(
	ctx context.Context,
	conn *dbus.Conn,
	dev *domain.WifiDevice,
	hasDiag bool,
	snap managedSnapshot,
) {
	st := dev.Station
	if st.ConnectedNetworkPath != "" {
		if netObj, ok := snap.networks[dbus.ObjectPath(st.ConnectedNetworkPath)]; ok {
			st.ConnectedNetworkName = netObj.Name
		}
	}

	var ordered []orderedNetworkEntry
	if err := conn.Object(iwdBusName, dbus.ObjectPath(dev.Path)).CallWithContext(
		ctx, iwdStationIface+".GetOrderedNetworks", 0,
	).Store(&ordered); err == nil {
		availableNames := make(map[string]struct{}, len(ordered))
		for _, entry := range ordered {
			netObj, ok := snap.networks[entry.Path]
			if !ok {
				continue
			}
			netObj.SignalStrength = entry.Signal
			if netObj.Known != nil {
				st.KnownNetworks = append(st.KnownNetworks, netObj)
				availableNames[netObj.Name] = struct{}{}
			} else {
				st.NewNetworks = append(st.NewNetworks, netObj)
			}
		}
		for _, kn := range snap.knownNetworks {
			if _, ok := availableNames[kn.Name]; !ok {
				st.UnavailableKnownNetworks = append(st.UnavailableKnownNetworks, kn)
			}
		}
	} else {
		for _, kn := range snap.knownNetworks {
			st.UnavailableKnownNetworks = append(st.UnavailableKnownNetworks, kn)
		}
	}
	sort.Slice(st.UnavailableKnownNetworks, func(i, j int) bool {
		return st.UnavailableKnownNetworks[i].Name < st.UnavailableKnownNetworks[j].Name
	})

	var hidden []hiddenAPEntry
	if err := conn.Object(iwdBusName, dbus.ObjectPath(dev.Path)).CallWithContext(
		ctx, iwdStationIface+".GetHiddenAccessPoints", 0,
	).Store(&hidden); err == nil {
		for _, h := range hidden {
			st.HiddenNetworks = append(st.HiddenNetworks, domain.WifiHiddenNetwork{
				Address:        h.Address,
				SignalStrength: h.Signal,
				Type:           domain.WifiNetworkType(strings.ToLower(strings.TrimSpace(h.Type))),
			})
		}
	}

	if st.State == "connected" && hasDiag {
		var diag map[string]dbus.Variant
		if err := conn.Object(iwdBusName, dbus.ObjectPath(dev.Path)).CallWithContext(
			ctx, iwdStationDiagIface+".GetDiagnostics", 0,
		).Store(&diag); err == nil {
			st.Diagnostic = &domain.WifiStationDiagnostic{
				ConnectedBSS: variantString(diag, "ConnectedBss"),
				FrequencyMHz: variantUint32(diag, "Frequency"),
				Channel:      variantUint16(diag, "Channel"),
				Security:     variantString(diag, "Security"),
				RSSI:         variantInt16(diag, "RSSI"),
			}
		}
	}
}

func (b *iwdBackend) populateAP(
	ctx context.Context,
	conn *dbus.Conn,
	dev *domain.WifiDevice,
	hasDiag bool,
) {
	ap := dev.AP
	if !ap.Started || !hasDiag {
		return
	}
	var clients []map[string]dbus.Variant
	if err := conn.Object(iwdBusName, dbus.ObjectPath(dev.Path)).CallWithContext(
		ctx, iwdAPDiagIface+".GetDiagnostics", 0,
	).Store(&clients); err == nil {
		for _, c := range clients {
			if addr := strings.TrimSpace(variantString(c, "Address")); addr != "" {
				ap.ConnectedDevices = append(ap.ConnectedDevices, addr)
			}
		}
	}
}

func (b *iwdBackend) setProperty(ctx context.Context, objPath dbus.ObjectPath, iface, prop string, val any) error {
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatIWDError(conn.Object(iwdBusName, objPath).CallWithContext(
		ctx, dbusPropertiesSet, 0, iface, prop, dbus.MakeVariant(val),
	).Err)
}

func (b *iwdBackend) callMethod(ctx context.Context, objPath dbus.ObjectPath, method string, args ...any) error {
	conn, err := b.getConn()
	if err != nil {
		return err
	}
	return formatIWDError(conn.Object(iwdBusName, objPath).CallWithContext(
		ctx, method, 0, args...,
	).Err)
}

func (b *iwdBackend) SetDevicePower(ctx context.Context, devicePath string, on bool) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, iwdDeviceIface, "Powered", on)
}

func (b *iwdBackend) SetDeviceMode(ctx context.Context, devicePath string, mode domain.WifiMode) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	if mode != domain.WifiModeStation && mode != domain.WifiModeAP {
		return fmt.Errorf("unsupported wifi mode: %q", mode)
	}
	return b.setProperty(ctx, p, iwdDeviceIface, "Mode", string(mode))
}

func (b *iwdBackend) ScanStation(ctx context.Context, devicePath string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdStationIface+".Scan")
}

func (b *iwdBackend) ConnectNetwork(ctx context.Context, networkPath string) error {
	p, err := validateIWDObjectPath(networkPath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdNetworkIface+".Connect")
}

func (b *iwdBackend) DisconnectStation(ctx context.Context, devicePath string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdStationIface+".Disconnect")
}

func (b *iwdBackend) ConnectHiddenNetwork(ctx context.Context, devicePath, ssid string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ssid) == "" {
		return errors.New("SSID cannot be empty")
	}
	return b.callMethod(ctx, p, iwdStationIface+".ConnectHiddenNetwork", ssid)
}

func (b *iwdBackend) ForgetKnownNetwork(ctx context.Context, knownPath string) error {
	p, err := validateIWDObjectPath(knownPath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdKnownNetworkIface+".Forget")
}

func (b *iwdBackend) SetKnownNetworkAutoConnect(ctx context.Context, knownPath string, autoConnect bool) error {
	p, err := validateIWDObjectPath(knownPath)
	if err != nil {
		return err
	}
	return b.setProperty(ctx, p, iwdKnownNetworkIface, "AutoConnect", autoConnect)
}

func (b *iwdBackend) StartAP(ctx context.Context, devicePath, ssid, passphrase string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ssid) == "" {
		return errors.New("AP SSID cannot be empty")
	}
	return b.callMethod(ctx, p, iwdAPIface+".Start", ssid, passphrase)
}

func (b *iwdBackend) StopAP(ctx context.Context, devicePath string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdAPIface+".Stop")
}

func (b *iwdBackend) ScanAP(ctx context.Context, devicePath string) error {
	p, err := validateIWDObjectPath(devicePath)
	if err != nil {
		return err
	}
	return b.callMethod(ctx, p, iwdAPIface+".Scan")
}

func (b *iwdBackend) Close() error {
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

func parseManagedObjects(objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant) managedSnapshot {
	snap := managedSnapshot{
		devices:       []parsedDevice{},
		networks:      make(map[dbus.ObjectPath]domain.WifiNetwork),
		knownNetworks: make(map[dbus.ObjectPath]domain.WifiKnownNetwork),
	}

	adapters := make(map[dbus.ObjectPath]domain.WifiAdapter)
	for objPath, ifaces := range objs {
		props, ok := ifaces[iwdAdapterIface]
		if !ok {
			continue
		}
		modes := variantStringSlice(props, "SupportedModes")
		adapters[objPath] = domain.WifiAdapter{
			Path:           string(objPath),
			Name:           variantString(props, "Name"),
			Model:          variantString(props, "Model"),
			Vendor:         variantString(props, "Vendor"),
			SupportedModes: modes,
			Powered:        variantBool(props, "Powered"),
		}
	}

	for objPath, ifaces := range objs {
		props, ok := ifaces[iwdKnownNetworkIface]
		if !ok {
			continue
		}
		snap.knownNetworks[objPath] = domain.WifiKnownNetwork{
			Path:              string(objPath),
			Name:              variantString(props, "Name"),
			Type:              domain.WifiNetworkType(strings.ToLower(strings.TrimSpace(variantString(props, "Type")))),
			Hidden:            variantBool(props, "Hidden"),
			AutoConnect:       variantBool(props, "AutoConnect"),
			LastConnectedTime: variantString(props, "LastConnectedTime"),
		}
	}

	for objPath, ifaces := range objs {
		props, ok := ifaces[iwdNetworkIface]
		if !ok {
			continue
		}
		netObj := domain.WifiNetwork{
			Path:      string(objPath),
			Name:      variantString(props, "Name"),
			Type:      domain.WifiNetworkType(strings.ToLower(strings.TrimSpace(variantString(props, "Type")))),
			Connected: variantBool(props, "Connected"),
		}
		if knPath := dbus.ObjectPath(variantString(props, "KnownNetwork")); knPath != "" {
			if kn, ok := snap.knownNetworks[knPath]; ok {
				knCopy := kn
				netObj.Known = &knCopy
			}
		}
		snap.networks[objPath] = netObj
	}

	for objPath, ifaces := range objs {
		props, ok := ifaces[iwdDeviceIface]
		if !ok {
			continue
		}
		adapterPath := dbus.ObjectPath(variantString(props, "Adapter"))
		adapter := adapters[adapterPath]
		if adapter.SupportedModes == nil {
			adapter.SupportedModes = []string{}
		}
		if adapter.Path == "" {
			adapter.Path = string(adapterPath)
		}

		pd := parsedDevice{
			device: domain.WifiDevice{
				Path:    string(objPath),
				Name:    variantString(props, "Name"),
				Address: variantString(props, "Address"),
				Mode:    domain.WifiMode(strings.ToLower(strings.TrimSpace(variantString(props, "Mode")))),
				Powered: variantBool(props, "Powered"),
				Adapter: adapter,
			},
		}

		if stProps, ok := ifaces[iwdStationIface]; ok {
			pd.hasStation = true
			st := &domain.WifiStation{
				State:                    strings.ToLower(strings.TrimSpace(variantString(stProps, "State"))),
				Scanning:                 variantBool(stProps, "Scanning"),
				ConnectedNetworkPath:     variantString(stProps, "ConnectedNetwork"),
				KnownNetworks:            []domain.WifiNetwork{},
				UnavailableKnownNetworks: []domain.WifiKnownNetwork{},
				NewNetworks:              []domain.WifiNetwork{},
				HiddenNetworks:           []domain.WifiHiddenNetwork{},
			}
			if st.ConnectedNetworkPath != "" {
				if netObj, ok := snap.networks[dbus.ObjectPath(st.ConnectedNetworkPath)]; ok {
					st.ConnectedNetworkName = netObj.Name
				}
			}
			pd.device.Station = st
		}
		if _, ok := ifaces[iwdStationDiagIface]; ok {
			pd.hasStationDiag = true
		}

		if apProps, ok := ifaces[iwdAPIface]; ok {
			pd.hasAP = true
			ap := &domain.WifiAccessPoint{
				Started:          variantBool(apProps, "Started"),
				Name:             variantString(apProps, "Name"),
				FrequencyMHz:     variantUint32(apProps, "Frequency"),
				Scanning:         variantBoolPtr(apProps, "Scanning"),
				GroupCipher:      variantString(apProps, "GroupCipher"),
				PairwiseCiphers:  variantStringSlice(apProps, "PairwiseCiphers"),
				ConnectedDevices: []string{},
			}
			pd.device.AP = ap
		}
		if _, ok := ifaces[iwdAPDiagIface]; ok {
			pd.hasAPDiag = true
		}

		snap.devices = append(snap.devices, pd)
	}

	sort.Slice(snap.devices, func(i, j int) bool {
		return snap.devices[i].device.Name < snap.devices[j].device.Name
	})
	return snap
}

func validateIWDObjectPath(raw string) (dbus.ObjectPath, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("invalid iwd object path: %q", raw)
	}
	if !strings.HasPrefix(raw, "/net/connman/iwd/") {
		return "", fmt.Errorf("invalid iwd object path: %q", raw)
	}
	if strings.HasSuffix(raw, "/") || strings.Contains(raw, "//") || strings.Contains(raw, "..") {
		return "", fmt.Errorf("invalid iwd object path: %q", raw)
	}
	p := dbus.ObjectPath(raw)
	if !p.IsValid() {
		return "", fmt.Errorf("invalid iwd object path: %q", raw)
	}
	return p, nil
}

func formatIWDError(err error) error {
	if err == nil {
		return nil
	}
	if derr, ok := errors.AsType[dbus.Error](err); ok {
		switch derr.Name {
		case "org.freedesktop.DBus.Error.AccessDenied":
			return errors.New("insufficient permissions for iwd (join the network/wheel/netdev group or run with sudo)")
		case "net.connman.iwd.Aborted":
			return errors.New("operation aborted")
		case "net.connman.iwd.Busy", "net.connman.iwd.InProgress":
			return errors.New("operation already in progress")
		case "net.connman.iwd.Failed":
			return errors.New("operation failed")
		case "net.connman.iwd.NoAgent":
			return errors.New("no credential agent registered")
		case "net.connman.iwd.NotSupported":
			return errors.New("operation not supported")
		case "net.connman.iwd.NotAvailable":
			return errors.New("operation not available")
		case "net.connman.iwd.NotConnected":
			return errors.New("not connected")
		case "net.connman.iwd.NotConfigured":
			return errors.New("network is not configured")
		case "net.connman.iwd.InvalidFormat":
			return errors.New("invalid network format")
		case "net.connman.iwd.InvalidArguments":
			return errors.New("invalid arguments")
		case "net.connman.iwd.AlreadyExists":
			return errors.New("already exists")
		case "net.connman.iwd.NotFound":
			return errors.New("not found")
		}
	}
	if strings.Contains(err.Error(), "org.freedesktop.DBus.Error.AccessDenied") {
		return errors.New("insufficient permissions for iwd (join the network/wheel/netdev group or run with sudo)")
	}
	return err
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

func variantBoolPtr(props map[string]dbus.Variant, key string) *bool {
	v, ok := props[key]
	if !ok {
		return nil
	}
	b, ok := v.Value().(bool)
	if !ok {
		return nil
	}
	return &b
}

func variantUint32(props map[string]dbus.Variant, key string) uint32 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint32:
		return val
	case uint16:
		return uint32(val)
	case int32:
		if val >= 0 {
			return uint32(val)
		}
	case uint64:
		return uint32(val)
	}
	return 0
}

func variantUint16(props map[string]dbus.Variant, key string) uint16 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint16:
		return val
	case uint32:
		return uint16(val)
	case byte:
		return uint16(val)
	}
	return 0
}

func variantInt16(props map[string]dbus.Variant, key string) int16 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case int16:
		return val
	case int32:
		return int16(val)
	}
	return 0
}

func variantStringSlice(props map[string]dbus.Variant, key string) []string {
	v, ok := props[key]
	if !ok {
		return []string{}
	}
	switch val := v.Value().(type) {
	case []string:
		if val == nil {
			return []string{}
		}
		out := make([]string, len(val))
		copy(out, val)
		return out
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return []string{}
	}
}
