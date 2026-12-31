package bluetooth

import (
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
)

// classifyBluezConnectError inspects godbus Error.Name (which Error.Error()
// drops whenever Body contains a string) before falling back to text-based
// classification in domain.ClassifyBluetoothConnectError.
func classifyBluezConnectError(err error) error {
	if err == nil {
		return nil
	}
	de, ok := errors.AsType[dbus.Error](err)
	if !ok {
		return domain.ClassifyBluetoothConnectError(err)
	}

	bodyText := strings.ToLower(dbusErrorBodyText(de))
	if strings.Contains(bodyText, "rf-kill") || strings.Contains(bodyText, "rfkill") {
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothBlocked, Cause: err}
	}

	switch de.Name {
	case "org.bluez.Error.NotReady":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothAdapterOff, Cause: err}
	case "org.bluez.Error.AlreadyConnected":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothAlreadyConnected, Cause: err}
	case "org.bluez.Error.InProgress":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothBusy, Cause: err}
	case "org.bluez.Error.DoesNotExist", "org.freedesktop.DBus.Error.UnknownObject":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothDeviceNotFound, Cause: err}
	case "org.bluez.Error.NotSupported":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothProfileUnavailable, Cause: err}
	case "org.bluez.Error.Canceled":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothConnectionCanceled, Cause: err}
	case "org.bluez.Error.AuthenticationFailed",
		"org.bluez.Error.AuthenticationRejected",
		"org.bluez.Error.AuthenticationCanceled",
		"org.bluez.Error.AuthenticationTimeout",
		"org.bluez.Error.Rejected":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothAuthFailed, Cause: err}
	case "org.bluez.Error.ConnectionAttemptFailed",
		"org.freedesktop.DBus.Error.NoReply",
		"org.freedesktop.DBus.Error.Timeout",
		"org.freedesktop.DBus.Error.TimedOut":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothDeviceUnreachable, Cause: err}
	case "org.freedesktop.DBus.Error.ServiceUnknown",
		"org.freedesktop.DBus.Error.NameHasNoOwner",
		"org.freedesktop.DBus.Error.Disconnected",
		"org.freedesktop.DBus.Error.NoServer":
		return &domain.BluetoothConnectError{Reason: domain.ErrBluetoothServiceUnavailable, Cause: err}
	default:
		return domain.ClassifyBluetoothConnectError(err)
	}
}

func dbusErrorBodyText(de dbus.Error) string {
	if len(de.Body) == 0 {
		return de.Error()
	}
	parts := make([]string, 0, len(de.Body))
	for _, item := range de.Body {
		parts = append(parts, fmt.Sprint(item))
	}
	return strings.Join(parts, " ")
}
