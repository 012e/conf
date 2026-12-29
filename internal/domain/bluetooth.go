package domain

import "context"

// BluetoothStatus summarizes the default Bluetooth controller state.
type BluetoothStatus struct {
	Backend    string `json:"backend"`
	Controller string `json:"controller,omitempty"`
	Name       string `json:"name,omitempty"`
	Powered    bool   `json:"powered"`
}

// Bluetooth manages controller power state.
type Bluetooth interface {
	Status() (BluetoothStatus, error)
	SetPower(mode string) (BluetoothStatus, error)
}

// BluetoothRFKillState describes the kernel rfkill state for Bluetooth radios.
type BluetoothRFKillState string

const (
	BluetoothRFKillUnblocked   BluetoothRFKillState = "unblocked"
	BluetoothRFKillSoftBlocked BluetoothRFKillState = "soft-blocked"
	BluetoothRFKillHardBlocked BluetoothRFKillState = "hard-blocked"
	BluetoothRFKillUnknown     BluetoothRFKillState = "unknown"
)

// BluetoothAdapter summarizes a Bluetooth controller and its known devices.
type BluetoothAdapter struct {
	Name         string            `json:"name"`
	Address      string            `json:"address"`
	Alias        string            `json:"alias"`
	Powered      bool              `json:"powered"`
	Pairable     bool              `json:"pairable"`
	Discoverable bool              `json:"discoverable"`
	Discovering  bool              `json:"discovering"`
	Devices      []BluetoothDevice `json:"devices"`
}

// BluetoothDevice summarizes a paired or discovered Bluetooth device.
type BluetoothDevice struct {
	Address           string `json:"address"`
	Name              string `json:"name,omitempty"`
	Alias             string `json:"alias"`
	Icon              string `json:"icon,omitempty"`
	Paired            bool   `json:"paired"`
	Trusted           bool   `json:"trusted"`
	Connected         bool   `json:"connected"`
	BatteryPercentage *int   `json:"battery_percentage,omitempty"`
}

// BluetoothAuthKind identifies an interactive BlueZ pairing agent prompt.
type BluetoothAuthKind string

const (
	BluetoothAuthConfirmPasskey BluetoothAuthKind = "confirm-passkey"
	BluetoothAuthEnterPinCode   BluetoothAuthKind = "enter-pin-code"
	BluetoothAuthEnterPasskey   BluetoothAuthKind = "enter-passkey"
	BluetoothAuthDisplayPinCode BluetoothAuthKind = "display-pin-code"
	BluetoothAuthDisplayPasskey BluetoothAuthKind = "display-passkey"
)

// BluetoothAuthResponse carries the user's answer to a pairing agent prompt.
type BluetoothAuthResponse struct {
	Accepted bool
	Canceled bool
	PinCode  string
	Passkey  uint32
}

// BluetoothAuthRequest represents an incoming pairing agent prompt from BlueZ.
type BluetoothAuthRequest struct {
	Kind    BluetoothAuthKind
	Adapter string
	Device  string
	Passkey uint32
	PinCode string
	Entered uint16
	Reply   chan<- BluetoothAuthResponse
}

// BluetoothManager is an optional capability interface for full adapter and
// device management (used by the interactive Bluetooth TUI tab).
type BluetoothManager interface {
	Bluetooth
	ListAdapters(ctx context.Context) ([]BluetoothAdapter, error)
	SetAdapterPower(ctx context.Context, adapter string, on bool) error
	SetAdapterPairable(ctx context.Context, adapter string, on bool) error
	SetAdapterDiscoverable(ctx context.Context, adapter string, on bool) error
	StartDiscovery(ctx context.Context, adapter string) error
	StopDiscovery(ctx context.Context, adapter string) error
	ConnectDevice(ctx context.Context, adapter, address string) error
	DisconnectDevice(ctx context.Context, adapter, address string) error
	PairDevice(ctx context.Context, adapter, address string) error
	RemoveDevice(ctx context.Context, adapter, address string) error
	SetDeviceTrusted(ctx context.Context, adapter, address string, trusted bool) error
	SetDeviceAlias(ctx context.Context, adapter, address, alias string) error
}

// BluetoothAgentHost is an optional capability interface for backends that can
// host an interactive BlueZ pairing agent.
type BluetoothAgentHost interface {
	StartAgent(ctx context.Context) (<-chan BluetoothAuthRequest, func(), error)
}

// BluetoothCloser is an optional capability interface for backends holding
// long-lived resources (such as D-Bus connections or discovery sessions).
type BluetoothCloser interface {
	Close() error
}

// IsBluetoothMACAlias reports whether s looks like a 17-character MAC address
// using either ':' or '-' separators (e.g. "AA:BB:CC:DD:EE:FF" or "AA-BB-CC-DD-EE-FF").
func IsBluetoothMACAlias(s string) bool {
	if len(s) != 17 {
		return false
	}
	sep := s[2]
	if sep != ':' && sep != '-' {
		return false
	}
	for i := 0; i < 17; i++ {
		c := s[i]
		if (i+1)%3 == 0 {
			if c != sep {
				return false
			}
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}
