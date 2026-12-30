package domain_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"conf/internal/domain"
)

func TestBluetoothConnectError(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver", func(t *testing.T) {
		t.Parallel()
		var err *domain.BluetoothConnectError
		if got := err.Error(); got != "connection failed" {
			t.Fatalf("Error() = %q, want %q", got, "connection failed")
		}
		if got := err.Unwrap(); got != nil {
			t.Fatalf("Unwrap() = %v, want nil", got)
		}
	})

	t.Run("reason and cause", func(t *testing.T) {
		t.Parallel()
		cause := errors.New("raw dbus failure")
		err := &domain.BluetoothConnectError{
			Reason: domain.ErrBluetoothDeviceUnreachable,
			Cause:  cause,
		}
		if got := err.Error(); got != domain.ErrBluetoothDeviceUnreachable.Error() {
			t.Fatalf("Error() = %q, want %q", got, domain.ErrBluetoothDeviceUnreachable.Error())
		}
		if !errors.Is(err, domain.ErrBluetoothDeviceUnreachable) {
			t.Fatalf("expected errors.Is(err, ErrBluetoothDeviceUnreachable) = true")
		}
		if !errors.Is(err, cause) {
			t.Fatalf("expected errors.Is(err, cause) = true")
		}
	})

	t.Run("cause only", func(t *testing.T) {
		t.Parallel()
		cause := errors.New("custom cause")
		err := &domain.BluetoothConnectError{Cause: cause}
		if got := err.Error(); got != "custom cause" {
			t.Fatalf("Error() = %q, want %q", got, "custom cause")
		}
		if !errors.Is(err, cause) {
			t.Fatalf("expected errors.Is(err, cause) = true")
		}
	})

	t.Run("empty struct", func(t *testing.T) {
		t.Parallel()
		err := &domain.BluetoothConnectError{}
		if got := err.Error(); got != "connection failed" {
			t.Fatalf("Error() = %q, want %q", got, "connection failed")
		}
	})
}

func TestClassifyBluetoothConnectError(t *testing.T) {
	t.Parallel()

	if got := domain.ClassifyBluetoothConnectError(nil); got != nil {
		t.Fatalf("ClassifyBluetoothConnectError(nil) = %v, want nil", got)
	}

	already := &domain.BluetoothConnectError{
		Reason: domain.ErrBluetoothBusy,
		Cause:  errors.New("original"),
	}
	if got := domain.ClassifyBluetoothConnectError(already); !errors.Is(got, already) {
		t.Fatalf("expected already-classified error to be returned unchanged")
	}

	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "context canceled", err: fmt.Errorf("connect: %w", context.Canceled), want: domain.ErrBluetoothConnectionCanceled},
		{name: "context deadline exceeded", err: fmt.Errorf("connect: %w", context.DeadlineExceeded), want: domain.ErrBluetoothDeviceUnreachable},
		{name: "rfkill", err: errors.New("Operation not possible due to RF-kill"), want: domain.ErrBluetoothBlocked},
		{name: "adapter not powered", err: errors.New("br-connection-adapter-not-powered"), want: domain.ErrBluetoothAdapterOff},
		{name: "not ready", err: errors.New("org.bluez.Error.NotReady: Resource Not Ready"), want: domain.ErrBluetoothAdapterOff},
		{name: "no default controller", err: errors.New("No default controller available"), want: domain.ErrBluetoothAdapterOff},
		{name: "already connected", err: errors.New("br-connection-already-connected"), want: domain.ErrBluetoothAlreadyConnected},
		{name: "in progress", err: errors.New("org.bluez.Error.InProgress: Operation already in progress"), want: domain.ErrBluetoothBusy},
		{name: "br-connection-busy", err: errors.New("br-connection-busy"), want: domain.ErrBluetoothBusy},
		{name: "profile unavailable", err: errors.New("org.bluez.Error.Failed: br-connection-profile-unavailable"), want: domain.ErrBluetoothProfileUnavailable},
		{name: "protocol not available", err: errors.New("Failed to connect: org.bluez.Error.Failed Protocol not available"), want: domain.ErrBluetoothProfileUnavailable},
		{name: "key missing", err: errors.New("br-connection-key-missing"), want: domain.ErrBluetoothAuthFailed},
		{name: "auth failed", err: errors.New("org.bluez.Error.AuthenticationFailed"), want: domain.ErrBluetoothAuthFailed},
		{name: "canceled code", err: errors.New("br-connection-canceled"), want: domain.ErrBluetoothConnectionCanceled},
		{name: "le abort by local", err: errors.New("le-connection-abort-by-local"), want: domain.ErrBluetoothConnectionCanceled},
		{name: "refused code", err: errors.New("br-connection-refused"), want: domain.ErrBluetoothConnectionRefused},
		{name: "aborted by remote", err: errors.New("br-connection-aborted-by-remote"), want: domain.ErrBluetoothConnectionRefused},
		{name: "le refused", err: errors.New("le-connection-refused"), want: domain.ErrBluetoothConnectionRefused},
		{name: "not available", err: errors.New("Device AA:BB:CC:DD:EE:FF not available"), want: domain.ErrBluetoothDeviceNotFound},
		{name: "does not exist", err: errors.New("org.bluez.Error.DoesNotExist"), want: domain.ErrBluetoothDeviceNotFound},
		{name: "backend closed", err: errors.New("bluez backend is closed"), want: domain.ErrBluetoothServiceUnavailable},
		{name: "service unknown", err: errors.New("org.freedesktop.DBus.Error.ServiceUnknown"), want: domain.ErrBluetoothServiceUnavailable},
		{name: "page timeout", err: errors.New("br-connection-page-timeout"), want: domain.ErrBluetoothDeviceUnreachable},
		{name: "multiline bluetoothctl page timeout", err: errors.New("bluetoothctl connect AA:BB:CC:DD:EE:FF: exit status 1: Attempting to connect to AA:BB:CC:DD:EE:FF\nFailed to connect: org.bluez.Error.Failed br-connection-page-timeout"), want: domain.ErrBluetoothDeviceUnreachable},
		{name: "host is down", err: errors.New("Failed to connect: org.bluez.Error.Failed Host is down"), want: domain.ErrBluetoothDeviceUnreachable},
		{name: "command timed out", err: errors.New("command timed out after 3s: bluetoothctl connect AA:BB:CC:DD:EE:FF"), want: domain.ErrBluetoothDeviceUnreachable},
		{name: "unknown br-connection code", err: errors.New("br-connection-unknown"), want: domain.ErrBluetoothConnectFailed},
		{name: "unknown le-connection code", err: errors.New("le-connection-weird-error"), want: domain.ErrBluetoothConnectFailed},
		{name: "empty after stripping boilerplate", err: errors.New("bluetoothctl connect AA:BB:CC:DD:EE:FF: exit status 1: Attempting to connect to AA:BB:CC:DD:EE:FF\nFailed to connect: org.bluez.Error.Failed"), want: domain.ErrBluetoothConnectFailed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := domain.ClassifyBluetoothConnectError(tc.err)
			if !errors.Is(got, tc.want) {
				t.Fatalf("ClassifyBluetoothConnectError(%q) = %q, want sentinel %q", tc.err, got, tc.want)
			}
			if !errors.Is(got, tc.err) {
				t.Fatalf("expected original error to remain wrapped via Unwrap")
			}
			if strings.ContainsAny(got.Error(), "\r\n") {
				t.Fatalf("classified error must be single-line, got %q", got.Error())
			}
		})
	}

	t.Run("strips boilerplate for unrecognized errors", func(t *testing.T) {
		t.Parallel()
		raw := errors.New("bluetoothctl connect AA:BB:CC:DD:EE:FF: exit status 1: Attempting to connect to AA:BB:CC:DD:EE:FF\r\nFailed to connect: org.bluez.Error.Failed   weird   hardware   fault  ")
		got := domain.ClassifyBluetoothConnectError(raw)
		if got.Error() != "weird hardware fault" {
			t.Fatalf("got %q, want %q", got.Error(), "weird hardware fault")
		}
		if !errors.Is(got, raw) {
			t.Fatalf("expected original error to remain wrapped")
		}
	})
}
