package bluetooth

import (
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
)

func TestClassifyBluezConnectError(t *testing.T) {
	t.Parallel()

	if got := classifyBluezConnectError(nil); got != nil {
		t.Fatalf("classifyBluezConnectError(nil) = %v, want nil", got)
	}

	cases := []struct {
		name string
		err  error
		want error
	}{
		{
			name: "NotReady",
			err:  dbus.Error{Name: "org.bluez.Error.NotReady", Body: []any{"Resource Not Ready"}},
			want: domain.ErrBluetoothAdapterOff,
		},
		{
			name: "NotReady with rfkill body takes precedence",
			err:  dbus.Error{Name: "org.bluez.Error.NotReady", Body: []any{"Operation not possible due to RF-kill"}},
			want: domain.ErrBluetoothBlocked,
		},
		{
			name: "AlreadyConnected",
			err:  dbus.Error{Name: "org.bluez.Error.AlreadyConnected", Body: []any{"Already Connected"}},
			want: domain.ErrBluetoothAlreadyConnected,
		},
		{
			name: "InProgress",
			err:  dbus.Error{Name: "org.bluez.Error.InProgress", Body: []any{"In Progress"}},
			want: domain.ErrBluetoothBusy,
		},
		{
			name: "DoesNotExist",
			err:  dbus.Error{Name: "org.bluez.Error.DoesNotExist", Body: []any{"device not found"}},
			want: domain.ErrBluetoothDeviceNotFound,
		},
		{
			name: "UnknownObject",
			err:  dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject", Body: []any{"no such object"}},
			want: domain.ErrBluetoothDeviceNotFound,
		},
		{
			name: "NotSupported",
			err:  dbus.Error{Name: "org.bluez.Error.NotSupported", Body: []any{"Operation is not supported"}},
			want: domain.ErrBluetoothProfileUnavailable,
		},
		{
			name: "Canceled",
			err:  dbus.Error{Name: "org.bluez.Error.Canceled", Body: []any{"Canceled"}},
			want: domain.ErrBluetoothConnectionCanceled,
		},
		{
			name: "AuthenticationFailed",
			err:  dbus.Error{Name: "org.bluez.Error.AuthenticationFailed", Body: []any{"Authentication Failed"}},
			want: domain.ErrBluetoothAuthFailed,
		},
		{
			name: "ConnectionAttemptFailed",
			err:  dbus.Error{Name: "org.bluez.Error.ConnectionAttemptFailed", Body: []any{"Page Timeout"}},
			want: domain.ErrBluetoothDeviceUnreachable,
		},
		{
			name: "NoReply",
			err:  dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply", Body: []any{"Did not receive a reply"}},
			want: domain.ErrBluetoothDeviceUnreachable,
		},
		{
			name: "ServiceUnknown",
			err:  dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown", Body: []any{"name not provided"}},
			want: domain.ErrBluetoothServiceUnavailable,
		},
		{
			name: "Failed with br-connection-page-timeout",
			err:  dbus.Error{Name: "org.bluez.Error.Failed", Body: []any{"br-connection-page-timeout"}},
			want: domain.ErrBluetoothDeviceUnreachable,
		},
		{
			name: "Failed with br-connection-profile-unavailable",
			err:  dbus.Error{Name: "org.bluez.Error.Failed", Body: []any{"br-connection-profile-unavailable"}},
			want: domain.ErrBluetoothProfileUnavailable,
		},
		{
			name: "Failed with br-connection-refused",
			err:  dbus.Error{Name: "org.bluez.Error.Failed", Body: []any{"br-connection-refused"}},
			want: domain.ErrBluetoothConnectionRefused,
		},
		{
			name: "non-dbus error falls through",
			err:  errors.New("br-connection-key-missing"),
			want: domain.ErrBluetoothAuthFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := classifyBluezConnectError(tc.err)
			if !errors.Is(got, tc.want) {
				t.Fatalf("classifyBluezConnectError(%v) = %q, want sentinel %q", tc.err, got, tc.want)
			}
			if origDBus, isDBus := errors.AsType[dbus.Error](tc.err); isDBus {
				gotDBus, ok := errors.AsType[dbus.Error](got)
				if !ok || gotDBus.Name != origDBus.Name {
					t.Fatalf("expected original dbus.Error %q to remain unwrappable, got ok=%v err=%v", origDBus.Name, ok, gotDBus)
				}
			}
		})
	}
}
