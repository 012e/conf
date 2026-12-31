package domain

import (
	"context"
	"fmt"
	"strings"
)

// WifiStatus summarizes the default wireless device state.
type WifiStatus struct {
	Backend string `json:"backend"`
	Device  string `json:"device,omitempty"`
	Address string `json:"address,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Powered bool   `json:"powered"`
}

// Wifi manages basic wireless device power state.
type Wifi interface {
	Status() (WifiStatus, error)
	SetPower(mode string) (WifiStatus, error)
}

// WifiRFKillState describes the kernel rfkill state for WLAN radios.
type WifiRFKillState string

const (
	WifiRFKillUnblocked   WifiRFKillState = "unblocked"
	WifiRFKillSoftBlocked WifiRFKillState = "soft-blocked"
	WifiRFKillHardBlocked WifiRFKillState = "hard-blocked"
	WifiRFKillUnknown     WifiRFKillState = "unknown"
)

// WifiMode identifies whether a wireless device operates as a station or access point.
type WifiMode string

const (
	WifiModeStation WifiMode = "station"
	WifiModeAP      WifiMode = "ap"
)

// WifiNetworkType identifies a Wi-Fi network's security type.
type WifiNetworkType string

const (
	WifiNetworkOpen WifiNetworkType = "open"
	WifiNetworkWEP  WifiNetworkType = "wep"
	WifiNetworkPSK  WifiNetworkType = "psk"
	WifiNetworkEAP  WifiNetworkType = "8021x"
)

// WifiAdapter summarizes a physical wireless adapter.
type WifiAdapter struct {
	Path           string   `json:"path"`
	Name           string   `json:"name"`
	Model          string   `json:"model,omitempty"`
	Vendor         string   `json:"vendor,omitempty"`
	SupportedModes []string `json:"supported_modes"`
	Powered        bool     `json:"powered"`
}

// WifiDevice summarizes a wireless interface managed by iwd.
type WifiDevice struct {
	Path    string           `json:"path"`
	Name    string           `json:"name"`
	Address string           `json:"address"`
	Mode    WifiMode         `json:"mode"`
	Powered bool             `json:"powered"`
	Adapter WifiAdapter      `json:"adapter"`
	Station *WifiStation     `json:"station,omitempty"`
	AP      *WifiAccessPoint `json:"ap,omitempty"`
}

// WifiStation summarizes station-mode state and visible networks.
type WifiStation struct {
	State                    string                 `json:"state"`
	Scanning                 bool                   `json:"scanning"`
	ConnectedNetworkPath     string                 `json:"connected_network_path,omitempty"`
	ConnectedNetworkName     string                 `json:"connected_network_name,omitempty"`
	KnownNetworks            []WifiNetwork          `json:"known_networks"`
	UnavailableKnownNetworks []WifiKnownNetwork     `json:"unavailable_known_networks"`
	NewNetworks              []WifiNetwork          `json:"new_networks"`
	HiddenNetworks           []WifiHiddenNetwork    `json:"hidden_networks"`
	Diagnostic               *WifiStationDiagnostic `json:"diagnostic,omitempty"`
}

// WifiStationDiagnostic holds active connection diagnostics from iwd.
type WifiStationDiagnostic struct {
	ConnectedBSS string `json:"connected_bss,omitempty"`
	FrequencyMHz uint32 `json:"frequency_mhz,omitempty"`
	Channel      uint16 `json:"channel,omitempty"`
	Security     string `json:"security,omitempty"`
	RSSI         int16  `json:"rssi,omitempty"`
}

// WifiNetwork summarizes a discovered Wi-Fi network.
type WifiNetwork struct {
	Path           string            `json:"path"`
	Name           string            `json:"name"`
	Type           WifiNetworkType   `json:"type"`
	Connected      bool              `json:"connected"`
	SignalStrength int16             `json:"signal_strength"`
	Known          *WifiKnownNetwork `json:"known,omitempty"`
}

// WifiKnownNetwork summarizes a saved Wi-Fi profile.
type WifiKnownNetwork struct {
	Path              string          `json:"path"`
	Name              string          `json:"name"`
	Type              WifiNetworkType `json:"type"`
	Hidden            bool            `json:"hidden"`
	AutoConnect       bool            `json:"auto_connect"`
	LastConnectedTime string          `json:"last_connected_time,omitempty"`
}

// WifiHiddenNetwork summarizes a hidden access point reported by iwd.
type WifiHiddenNetwork struct {
	Address        string          `json:"address"`
	SignalStrength int16           `json:"signal_strength"`
	Type           WifiNetworkType `json:"type"`
}

// WifiAccessPoint summarizes access-point-mode state.
type WifiAccessPoint struct {
	Started          bool     `json:"started"`
	Name             string   `json:"name,omitempty"`
	FrequencyMHz     uint32   `json:"frequency_mhz,omitempty"`
	Scanning         *bool    `json:"scanning,omitempty"`
	GroupCipher      string   `json:"group_cipher,omitempty"`
	PairwiseCiphers  []string `json:"pairwise_ciphers"`
	ConnectedDevices []string `json:"connected_devices"`
}

// WifiEAPMethod identifies a WPA Enterprise (802.1X) configuration method.
type WifiEAPMethod string

const (
	WifiEAPTLS     WifiEAPMethod = "TLS"
	WifiEAPTTLS    WifiEAPMethod = "TTLS"
	WifiEAPPEAP    WifiEAPMethod = "PEAP"
	WifiEAPPWD     WifiEAPMethod = "PWD"
	WifiEAPEduroam WifiEAPMethod = "Eduroam"
)

// WifiEnterpriseProfile holds user-supplied 802.1X profile settings for iwd.
type WifiEnterpriseProfile struct {
	SSID             string        `json:"ssid"`
	Method           WifiEAPMethod `json:"method"`
	Identity         string        `json:"identity"`
	Password         string        `json:"password,omitempty"`
	ServerDomainMask string        `json:"server_domain_mask,omitempty"`
	CACert           string        `json:"ca_cert,omitempty"`
	ClientCert       string        `json:"client_cert,omitempty"`
	ClientKey        string        `json:"client_key,omitempty"`
	KeyPassphrase    string        `json:"key_passphrase,omitempty"`
	Phase2Method     string        `json:"phase2_method,omitempty"`
	Phase2Identity   string        `json:"phase2_identity,omitempty"`
	Phase2Password   string        `json:"phase2_password,omitempty"`
}

// WifiAuthKind identifies an interactive iwd agent credential prompt.
type WifiAuthKind string

const (
	WifiAuthPassphrase           WifiAuthKind = "passphrase"
	WifiAuthPrivateKeyPassphrase WifiAuthKind = "private-key-passphrase"
	WifiAuthUserPassword         WifiAuthKind = "user-password"
	WifiAuthUserNameAndPassword  WifiAuthKind = "username-and-password"
)

// WifiAuthResponse carries the user's answer to an iwd agent credential prompt.
type WifiAuthResponse struct {
	Submitted  bool
	Canceled   bool
	Passphrase string
	Username   string
	Password   string
}

// WifiAuthRequest represents an incoming credential prompt from iwd.
type WifiAuthRequest struct {
	Kind        WifiAuthKind
	NetworkPath string
	NetworkName string
	Username    string
	Reply       chan<- WifiAuthResponse
}

// WifiManager is an optional capability interface for full wireless device,
// station, access point, QR sharing, and enterprise profile management.
type WifiManager interface {
	Wifi
	ListDevices(ctx context.Context) ([]WifiDevice, error)
	SetDevicePower(ctx context.Context, devicePath string, on bool) error
	SetDeviceMode(ctx context.Context, devicePath string, mode WifiMode) error
	ScanStation(ctx context.Context, devicePath string) error
	ConnectNetwork(ctx context.Context, networkPath string) error
	DisconnectStation(ctx context.Context, devicePath string) error
	ConnectHiddenNetwork(ctx context.Context, devicePath, ssid string) error
	ForgetKnownNetwork(ctx context.Context, knownPath string) error
	SetKnownNetworkAutoConnect(ctx context.Context, knownPath string, autoConnect bool) error
	StartAP(ctx context.Context, devicePath, ssid, passphrase string) error
	StopAP(ctx context.Context, devicePath string) error
	ScanAP(ctx context.Context, devicePath string) error
	ReadNetworkPassphrase(ctx context.Context, ssid string) (string, error)
	SaveEnterpriseProfile(ctx context.Context, profile WifiEnterpriseProfile) error
}

// WifiPassphraseConnector is an optional capability interface for backends
// (such as NetworkManager) that accept a passphrase up front when creating
// and activating a new PSK connection, avoiding races with desktop secret agents.
type WifiPassphraseConnector interface {
	ConnectNetworkWithPassphrase(ctx context.Context, networkPath, passphrase string) error
}

// WifiAgentHost is an optional capability interface for backends that can host
// an interactive iwd credential agent.
type WifiAgentHost interface {
	StartAgent(ctx context.Context) (<-chan WifiAuthRequest, func(), error)
}

// WifiEventKind describes what changed on a wireless backend.
type WifiEventKind string

const (
	WifiEventScanStarted  WifiEventKind = "scan-started"
	WifiEventScanFinished WifiEventKind = "scan-finished"
	WifiEventStateChanged WifiEventKind = "state-changed"
)

// WifiEvent notifies listeners that wireless state or scan progress changed.
type WifiEvent struct {
	Kind       WifiEventKind
	DevicePath string
}

// WifiWatcher is an optional capability interface for backends that can push
// state and scan change notifications instead of relying solely on polling.
type WifiWatcher interface {
	Watch(ctx context.Context) (<-chan WifiEvent, func(), error)
}

// WifiCloser is an optional capability interface for backends holding
// long-lived resources such as D-Bus connections.
type WifiCloser interface {
	Close() error
}

// WifiSignalPercent converts iwd's signal strength (dBm * 100) into a 0..100 percentage.
func WifiSignalPercent(signalStrength int16) int {
	dbm := int(signalStrength) / 100
	if dbm >= -50 {
		return 100
	}
	if dbm <= -100 {
		return 0
	}
	return 2 * (100 + dbm)
}

var wifiQRReplacer = strings.NewReplacer(
	`\`, `\\`,
	`;`, `\;`,
	`,`, `\,`,
	`"`, `\"`,
	`:`, `\:`,
)

// EscapeWifiQRValue escapes special characters in a ZXing Wi-Fi QR URI field.
func EscapeWifiQRValue(s string) string {
	return wifiQRReplacer.Replace(s)
}

// FormatWifiQRPayload formats WPA Wi-Fi credentials according to the ZXing URI scheme.
func FormatWifiQRPayload(ssid, passphrase string) string {
	return fmt.Sprintf("WIFI:T:WPA;S:%s;P:%s;;", EscapeWifiQRValue(ssid), EscapeWifiQRValue(passphrase))
}
