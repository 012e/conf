package bluetooth

import (
	"context"
	"strings"
	"testing"
	"time"

	"conf/internal/dbusmock"
	"conf/internal/dbusx"
	"conf/internal/domain"
	"conf/internal/registry"
)

func newTestBluezBackend(t *testing.T, adapters ...*dbusmock.BluezAdapter) (*dbusmock.BluezBus, *bluezBackend) {
	t.Helper()
	bus := dbusmock.StartBluez(t, adapters...)
	raw, err := bluezFactoryWithDial(dbusx.DialAddress(bus.Addr())).New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	b, ok := raw.(*bluezBackend)
	if !ok {
		t.Fatalf("expected *bluezBackend, got %T", raw)
	}
	t.Cleanup(func() {
		_ = b.Close()
	})
	return bus, b
}

func testBluezAdapter(devices ...*dbusmock.BluezDevice) *dbusmock.BluezAdapter {
	return &dbusmock.BluezAdapter{
		Name:         "hci0",
		Address:      "00:11:22:33:44:55",
		Alias:        "desk-bt",
		Powered:      true,
		Pairable:     false,
		Discoverable: false,
		Discovering:  false,
		Devices:      devices,
	}
}

func TestBluezProbe(t *testing.T) {
	t.Parallel()

	t.Run("ok with adapter", func(t *testing.T) {
		t.Parallel()
		bus := dbusmock.StartBluez(t, testBluezAdapter())
		res := bluezFactoryWithDial(dbusx.DialAddress(bus.Addr())).Probe()
		if !res.OK {
			t.Fatalf("Probe() = %+v, want OK=true", res)
		}
		if !strings.Contains(res.Reason, "1 adapter(s)") {
			t.Fatalf("Probe().Reason = %q, want mention of 1 adapter(s)", res.Reason)
		}
	})

	t.Run("fails with zero adapters", func(t *testing.T) {
		t.Parallel()
		bus := dbusmock.StartBluez(t)
		res := bluezFactoryWithDial(dbusx.DialAddress(bus.Addr())).Probe()
		if res.OK || res.Kind != registry.KindNotApplicable {
			t.Fatalf("Probe() = %+v, want OK=false", res)
		}
		if !strings.Contains(res.Reason, "no Bluetooth adapters") {
			t.Fatalf("Probe().Reason = %q, want mention of no Bluetooth adapters", res.Reason)
		}
	})

	t.Run("fails on invalid bus address", func(t *testing.T) {
		t.Parallel()
		res := bluezFactoryWithDial(dbusx.DialAddress("unix:path=/nonexistent")).Probe()
		if res.OK || res.Kind != registry.KindUnreachable || res.Tool != "bluetoothd" {
			t.Fatalf("Probe() = %+v, want OK=false", res)
		}
	})
}

func TestBluezLifecycle(t *testing.T) {
	t.Parallel()

	batt := byte(87)
	bus, b := newTestBluezBackend(t, testBluezAdapter(&dbusmock.BluezDevice{
		Address:   "AA:BB:CC:DD:EE:01",
		Name:      "Headphones",
		Alias:     "My Cans",
		Icon:      "audio-headphones",
		Paired:    true,
		Trusted:   false,
		Connected: false,
		Battery:   &batt,
	}))
	ctx := t.Context()

	status, err := b.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if status.Backend != "bluez" || status.Controller != "00:11:22:33:44:55" || status.Name != "desk-bt" || !status.Powered {
		t.Fatalf("unexpected Status(): %+v", status)
	}

	// SetPower off -> on -> toggle -> toggle.
	for _, tc := range []struct {
		mode string
		want bool
	}{
		{"off", false},
		{"on", true},
		{"toggle", false},
		{"toggle", true},
	} {
		st, err := b.SetPower(tc.mode)
		if err != nil {
			t.Fatalf("SetPower(%q) error: %v", tc.mode, err)
		}
		if st.Powered != tc.want {
			t.Fatalf("SetPower(%q).Powered = %v, want %v", tc.mode, st.Powered, tc.want)
		}
		if got := bus.Adapter("hci0").Powered; got != tc.want {
			t.Fatalf("mock Powered after SetPower(%q) = %v, want %v", tc.mode, got, tc.want)
		}
	}

	// Direct adapter property setters.
	if err := b.SetAdapterPower(ctx, "hci0", false); err != nil {
		t.Fatalf("SetAdapterPower(false) error: %v", err)
	}
	if err := b.SetAdapterPairable(ctx, "hci0", true); err != nil {
		t.Fatalf("SetAdapterPairable(true) error: %v", err)
	}
	if err := b.SetAdapterDiscoverable(ctx, "hci0", true); err != nil {
		t.Fatalf("SetAdapterDiscoverable(true) error: %v", err)
	}

	adapters, err := b.ListAdapters(ctx)
	if err != nil {
		t.Fatalf("ListAdapters() error: %v", err)
	}
	if len(adapters) != 1 {
		t.Fatalf("len(ListAdapters()) = %d, want 1", len(adapters))
	}
	a := adapters[0]
	if a.Name != "hci0" || a.Powered || !a.Pairable || !a.Discoverable {
		t.Fatalf("unexpected adapter state: %+v", a)
	}
	if len(a.Devices) != 1 {
		t.Fatalf("len(a.Devices) = %d, want 1", len(a.Devices))
	}
	d := a.Devices[0]
	if d.Address != "AA:BB:CC:DD:EE:01" || d.Alias != "My Cans" || d.BatteryPercentage == nil || *d.BatteryPercentage != 87 {
		t.Fatalf("unexpected device snapshot: %+v", d)
	}
}

func TestBluezDevices(t *testing.T) {
	t.Parallel()

	const devAddr = "AA:BB:CC:DD:EE:10"
	bus, b := newTestBluezBackend(t, testBluezAdapter(&dbusmock.BluezDevice{
		Address: devAddr,
		Name:    "Speaker",
		Alias:   "Speaker",
		Paired:  true,
	}))
	ctx := t.Context()

	if err := b.ConnectDevice(ctx, "hci0", devAddr); err != nil {
		t.Fatalf("ConnectDevice() error: %v", err)
	}
	if dev, ok := bus.Device("hci0", devAddr); !ok || !dev.Connected {
		t.Fatalf("expected connected device, got %+v (ok=%v)", dev, ok)
	}

	if err := b.DisconnectDevice(ctx, "hci0", devAddr); err != nil {
		t.Fatalf("DisconnectDevice() error: %v", err)
	}
	if dev, ok := bus.Device("hci0", devAddr); !ok || dev.Connected {
		t.Fatalf("expected disconnected device, got %+v (ok=%v)", dev, ok)
	}

	if err := b.SetDeviceTrusted(ctx, "hci0", devAddr, true); err != nil {
		t.Fatalf("SetDeviceTrusted(true) error: %v", err)
	}
	if dev, ok := bus.Device("hci0", devAddr); !ok || !dev.Trusted {
		t.Fatalf("expected trusted device, got %+v (ok=%v)", dev, ok)
	}

	if err := b.SetDeviceAlias(ctx, "hci0", devAddr, "Living Room"); err != nil {
		t.Fatalf("SetDeviceAlias() error: %v", err)
	}
	if dev, ok := bus.Device("hci0", devAddr); !ok || dev.Alias != "Living Room" {
		t.Fatalf("expected alias %q, got %+v (ok=%v)", "Living Room", dev, ok)
	}

	if err := b.RemoveDevice(ctx, "hci0", devAddr); err != nil {
		t.Fatalf("RemoveDevice() error: %v", err)
	}
	if _, ok := bus.Device("hci0", devAddr); ok {
		t.Fatalf("device %s still present after RemoveDevice()", devAddr)
	}
}

func TestBluezDiscovery(t *testing.T) {
	t.Parallel()

	bus, b := newTestBluezBackend(t, testBluezAdapter())
	ctx := t.Context()

	if err := b.StartDiscovery(ctx, "hci0"); err != nil {
		t.Fatalf("StartDiscovery() error: %v", err)
	}
	if !bus.Adapter("hci0").Discovering {
		t.Fatal("expected adapter Discovering=true after StartDiscovery")
	}

	if err := b.StopDiscovery(ctx, "hci0"); err != nil {
		t.Fatalf("StopDiscovery() error: %v", err)
	}
	if bus.Adapter("hci0").Discovering {
		t.Fatal("expected adapter Discovering=false after StopDiscovery")
	}
	if got := bus.StopDiscoveryCount("hci0"); got != 1 {
		t.Fatalf("StopDiscoveryCount(hci0) = %d, want 1", got)
	}

	// Start discovery and register an agent, then rely on Close() for cleanup.
	if err := b.StartDiscovery(ctx, "hci0"); err != nil {
		t.Fatalf("second StartDiscovery() error: %v", err)
	}
	_, _, err := b.StartAgent(ctx)
	if err != nil {
		t.Fatalf("StartAgent() error: %v", err)
	}
	if !bus.AgentRegistered() {
		t.Fatal("expected AgentRegistered()=true after StartAgent")
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if got := bus.StopDiscoveryCount("hci0"); got < 2 {
		t.Fatalf("StopDiscoveryCount(hci0) after Close = %d, want >= 2", got)
	}
	if bus.AgentRegistered() {
		t.Fatal("expected AgentRegistered()=false after Close")
	}
	if bus.Adapter("hci0").Discovering {
		t.Fatal("expected adapter Discovering=false after Close")
	}

	// Close is idempotent.
	if err := b.Close(); err != nil {
		t.Fatalf("second Close() error: %v", err)
	}
}

func TestBluezAgentPairing(t *testing.T) {
	t.Parallel()

	t.Run("confirm passkey accepted", func(t *testing.T) {
		t.Parallel()
		const devAddr = "AA:BB:CC:DD:EE:21"
		const passkey = uint32(123456)
		bus, b := newTestBluezBackend(t, testBluezAdapter(&dbusmock.BluezDevice{
			Address:     devAddr,
			Name:        "Phone",
			PairMode:    dbusmock.BluezPairConfirmPasskey,
			PairPasskey: passkey,
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		reqCh, stopAgent, err := b.StartAgent(ctx)
		if err != nil {
			t.Fatalf("StartAgent() error: %v", err)
		}
		defer stopAgent()

		pairErrCh := make(chan error, 1)
		go func() {
			pairErrCh <- b.PairDevice(ctx, "hci0", devAddr)
		}()

		select {
		case req := <-reqCh:
			if req.Kind != domain.BluetoothAuthConfirmPasskey {
				t.Fatalf("req.Kind = %q, want %q", req.Kind, domain.BluetoothAuthConfirmPasskey)
			}
			if req.Adapter != "hci0" || req.Device != devAddr || req.Passkey != passkey {
				t.Fatalf("unexpected auth request: %+v", req)
			}
			req.Reply <- domain.BluetoothAuthResponse{Accepted: true}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for auth request: %v", ctx.Err())
		}

		if err := <-pairErrCh; err != nil {
			t.Fatalf("PairDevice() error: %v", err)
		}
		if dev, ok := bus.Device("hci0", devAddr); !ok || !dev.Paired {
			t.Fatalf("expected device to be paired, got %+v (ok=%v)", dev, ok)
		}
	})

	t.Run("enter pin accepted", func(t *testing.T) {
		t.Parallel()
		const devAddr = "AA:BB:CC:DD:EE:22"
		const pin = "4321"
		bus, b := newTestBluezBackend(t, testBluezAdapter(&dbusmock.BluezDevice{
			Address:  devAddr,
			Name:     "Keyboard",
			PairMode: dbusmock.BluezPairEnterPin,
			PairPin:  pin,
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		reqCh, stopAgent, err := b.StartAgent(ctx)
		if err != nil {
			t.Fatalf("StartAgent() error: %v", err)
		}
		defer stopAgent()

		pairErrCh := make(chan error, 1)
		go func() {
			pairErrCh <- b.PairDevice(ctx, "hci0", devAddr)
		}()

		select {
		case req := <-reqCh:
			if req.Kind != domain.BluetoothAuthEnterPinCode {
				t.Fatalf("req.Kind = %q, want %q", req.Kind, domain.BluetoothAuthEnterPinCode)
			}
			if req.Adapter != "hci0" || req.Device != devAddr {
				t.Fatalf("unexpected auth request: %+v", req)
			}
			req.Reply <- domain.BluetoothAuthResponse{Accepted: true, PinCode: pin}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for auth request: %v", ctx.Err())
		}

		if err := <-pairErrCh; err != nil {
			t.Fatalf("PairDevice() error: %v", err)
		}
		if dev, ok := bus.Device("hci0", devAddr); !ok || !dev.Paired {
			t.Fatalf("expected device to be paired, got %+v (ok=%v)", dev, ok)
		}
	})

	t.Run("enter pin canceled", func(t *testing.T) {
		t.Parallel()
		const devAddr = "AA:BB:CC:DD:EE:23"
		bus, b := newTestBluezBackend(t, testBluezAdapter(&dbusmock.BluezDevice{
			Address:  devAddr,
			Name:     "Keyboard",
			PairMode: dbusmock.BluezPairEnterPin,
			PairPin:  "9876",
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		reqCh, stopAgent, err := b.StartAgent(ctx)
		if err != nil {
			t.Fatalf("StartAgent() error: %v", err)
		}
		defer stopAgent()

		pairErrCh := make(chan error, 1)
		go func() {
			pairErrCh <- b.PairDevice(ctx, "hci0", devAddr)
		}()

		select {
		case req := <-reqCh:
			if req.Kind != domain.BluetoothAuthEnterPinCode {
				t.Fatalf("req.Kind = %q, want %q", req.Kind, domain.BluetoothAuthEnterPinCode)
			}
			req.Reply <- domain.BluetoothAuthResponse{Canceled: true}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for auth request: %v", ctx.Err())
		}

		if err := <-pairErrCh; err == nil {
			t.Fatal("expected PairDevice() error when canceled, got nil")
		}
		if dev, ok := bus.Device("hci0", devAddr); !ok || dev.Paired {
			t.Fatalf("expected device to remain unpaired, got %+v (ok=%v)", dev, ok)
		}
	})
}
