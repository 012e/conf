package domain

import (
	"context"
	"errors"
	"strings"
)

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
	for i := range 17 {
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

// Sentinel errors describing common Bluetooth connection failure causes.
var (
	ErrBluetoothDeviceUnreachable  = errors.New("device didn't respond (check power and range)")
	ErrBluetoothProfileUnavailable = errors.New("profile unavailable (check PipeWire/PulseAudio)")
	ErrBluetoothAdapterOff         = errors.New("bluetooth adapter is turned off")
	ErrBluetoothConnectionRefused  = errors.New("device refused the connection")
	ErrBluetoothConnectionCanceled = errors.New("connection canceled")
	ErrBluetoothAuthFailed         = errors.New("authentication failed — try re-pairing")
	ErrBluetoothBusy               = errors.New("connection already in progress")
	ErrBluetoothAlreadyConnected   = errors.New("already connected")
	ErrBluetoothDeviceNotFound     = errors.New("device not found — scan again or re-pair")
	ErrBluetoothServiceUnavailable = errors.New("bluetooth service is unavailable")
	ErrBluetoothBlocked            = errors.New("bluetooth is blocked by rfkill")
	ErrBluetoothConnectFailed      = errors.New("connection failed — check power and range")
)

// BluetoothConnectError pairs a user-friendly Reason sentinel with the
// underlying Cause error so callers can display Reason while still matching
// Cause via errors.Is / errors.AsType.
type BluetoothConnectError struct {
	Reason error
	Cause  error
}

// Error implements the error interface, returning the concise user-friendly reason.
func (e *BluetoothConnectError) Error() string {
	if e == nil {
		return "connection failed"
	}
	if e.Reason != nil {
		return e.Reason.Error()
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return "connection failed"
}

// Unwrap returns both Reason and Cause so errors.Is and errors.AsType match either.
func (e *BluetoothConnectError) Unwrap() []error {
	if e == nil {
		return nil
	}
	var errs []error
	if e.Reason != nil {
		errs = append(errs, e.Reason)
	}
	if e.Cause != nil {
		errs = append(errs, e.Cause)
	}
	return errs
}

// ClassifyBluetoothConnectError wraps err in a *BluetoothConnectError with a
// user-friendly sentinel Reason derived from context errors or raw BlueZ /
// bluetoothctl error text. Already-classified errors are returned as-is.
func ClassifyBluetoothConnectError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*BluetoothConnectError](err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return &BluetoothConnectError{Reason: ErrBluetoothConnectionCanceled, Cause: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &BluetoothConnectError{Reason: ErrBluetoothDeviceUnreachable, Cause: err}
	}

	lower := strings.ToLower(err.Error())
	switch {
	case containsAny(lower, "rf-kill", "rfkill"):
		return &BluetoothConnectError{Reason: ErrBluetoothBlocked, Cause: err}
	case containsAny(lower, "br-connection-adapter-not-powered", "org.bluez.error.notready", "resource not ready", "no default controller", "not powered", "adapter not ready"):
		return &BluetoothConnectError{Reason: ErrBluetoothAdapterOff, Cause: err}
	case containsAny(lower, "br-connection-already-connected", "org.bluez.error.alreadyconnected", "already connected"):
		return &BluetoothConnectError{Reason: ErrBluetoothAlreadyConnected, Cause: err}
	case containsAny(lower, "org.bluez.error.inprogress", "operation already in progress", "br-connection-busy", "resource temporarily unavailable", "device or resource busy"):
		return &BluetoothConnectError{Reason: ErrBluetoothBusy, Cause: err}
	case containsAny(lower, "br-connection-profile-unavailable", "protocol not available", "org.bluez.error.notsupported", "profile unavailable"):
		return &BluetoothConnectError{Reason: ErrBluetoothProfileUnavailable, Cause: err}
	case containsAny(lower, "br-connection-key-missing", "org.bluez.error.authentication", "authentication failed", "authentication rejected", "authentication canceled", "authentication timeout", "key missing"):
		return &BluetoothConnectError{Reason: ErrBluetoothAuthFailed, Cause: err}
	case containsAny(lower, "br-connection-canceled", "le-connection-abort-by-local", "org.bluez.error.canceled", "command canceled"):
		return &BluetoothConnectError{Reason: ErrBluetoothConnectionCanceled, Cause: err}
	case containsAny(lower, "br-connection-refused", "br-connection-aborted-by-remote", "le-connection-refused", "connection refused", "software caused connection abort"):
		return &BluetoothConnectError{Reason: ErrBluetoothConnectionRefused, Cause: err}
	case containsAny(lower, "org.bluez.error.doesnotexist", "does not exist", "unknownobject", "not available"):
		return &BluetoothConnectError{Reason: ErrBluetoothDeviceNotFound, Cause: err}
	case containsAny(lower, "bluez backend is closed", "serviceunknown", "namehasnoowner", "org.freedesktop.dbus.error.disconnected", "connection closed"):
		return &BluetoothConnectError{Reason: ErrBluetoothServiceUnavailable, Cause: err}
	case containsAny(lower, "br-connection-page-timeout", "br-connection-timeout", "le-connection-timeout", "page timeout", "host is down", "connection timed out", "timed out", "deadline exceeded", "connectionattemptfailed", "no route to host"):
		return &BluetoothConnectError{Reason: ErrBluetoothDeviceUnreachable, Cause: err}
	case containsAny(lower, "br-connection-", "le-connection-"):
		return &BluetoothConnectError{Reason: ErrBluetoothConnectFailed, Cause: err}
	}

	cleaned := cleanConnectErrorDetail(err.Error())
	if cleaned == "" {
		return &BluetoothConnectError{Reason: ErrBluetoothConnectFailed, Cause: err}
	}
	return &BluetoothConnectError{Reason: errors.New(cleaned), Cause: err}
}

func containsAny(s string, substrs ...string) bool {
	for _, sub := range substrs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func cleanConnectErrorDetail(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")

	var parts []string
	for line := range strings.SplitSeq(normalized, "\n") {
		s := strings.TrimSpace(line)
		s = stripCommandPrefix(s)
		s = stripExitStatusPrefix(s)
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(s), "attempting to connect to") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(s), "failed to connect:") {
			s = strings.TrimSpace(s[len("failed to connect:"):])
		}
		s = stripDBusErrorPrefix(s)
		s = strings.Join(strings.Fields(s), " ")
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

func stripCommandPrefix(s string) string {
	for _, prefix := range []string{"bluetoothctl connect ", "bluetoothctl select "} {
		if !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := s[len(prefix):]
		if _, after, ok := strings.Cut(rest, ": "); ok {
			return strings.TrimSpace(after)
		}
		if strings.HasSuffix(rest, ":") {
			return ""
		}
	}
	return s
}

func stripExitStatusPrefix(s string) string {
	if !strings.HasPrefix(s, "exit status ") {
		return s
	}
	rest := s[len("exit status "):]
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return s
	}
	after := rest[i:]
	if after == "" {
		return ""
	}
	if strings.HasPrefix(after, ": ") {
		return strings.TrimSpace(after[2:])
	}
	if after == ":" {
		return ""
	}
	return s
}

func stripDBusErrorPrefix(s string) string {
	for _, prefix := range []string{"org.bluez.Error.", "org.freedesktop.DBus.Error."} {
		if !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := s[len(prefix):]
		if idx := strings.IndexAny(rest, ": "); idx >= 0 {
			token := rest[:idx]
			if token != "" {
				return strings.TrimSpace(strings.TrimLeft(rest[idx:], ": "))
			}
		} else if rest != "" {
			return ""
		}
	}
	return s
}
