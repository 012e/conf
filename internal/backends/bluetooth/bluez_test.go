package bluetooth

import (
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
)

func TestBluezFactoryMetadata(t *testing.T) {
	t.Parallel()
	f := BluezFactory()
	if f.Name != "bluez" {
		t.Fatalf("Name = %q, want %q", f.Name, "bluez")
	}
	if f.Priority != 110 {
		t.Fatalf("Priority = %d, want 110", f.Priority)
	}
	if f.Probe == nil || f.New == nil {
		t.Fatalf("expected Probe and New to be non-nil")
	}
}

func TestParseManagedObjects(t *testing.T) {
	t.Parallel()
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/org/bluez/hci1": {
			bluezAdapterIface: {
				"Address":      dbus.MakeVariant("11:22:33:44:55:66"),
				"Alias":        dbus.MakeVariant(""), // fallback to Name ("hci1")
				"Powered":      dbus.MakeVariant(false),
				"Pairable":     dbus.MakeVariant(true),
				"Discoverable": dbus.MakeVariant(false),
				"Discovering":  dbus.MakeVariant(true),
			},
		},
		"/org/bluez/hci0": {
			bluezAdapterIface: {
				"Address":      dbus.MakeVariant("AA:BB:CC:DD:EE:FF"),
				"Alias":        dbus.MakeVariant("Main Radio"),
				"Powered":      dbus.MakeVariant(true),
				"Pairable":     dbus.MakeVariant(true),
				"Discoverable": dbus.MakeVariant(true),
				"Discovering":  dbus.MakeVariant(false),
			},
		},
		"/org/bluez/hci0/dev_CC_DD_EE_FF_00_11": {
			bluezDeviceIface: {
				"Adapter":   dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci0")),
				"Address":   dbus.MakeVariant("CC:DD:EE:FF:00:11"),
				"Name":      dbus.MakeVariant("WH-1000XM5"),
				"Alias":     dbus.MakeVariant("My Headphones"),
				"Icon":      dbus.MakeVariant("audio-headset"),
				"Paired":    dbus.MakeVariant(true),
				"Trusted":   dbus.MakeVariant(true),
				"Connected": dbus.MakeVariant(true),
			},
			bluezBatteryIface: {
				"Percentage": dbus.MakeVariant(byte(87)),
			},
		},
		"/org/bluez/hci0/dev_00_11_22_33_44_55": {
			bluezDeviceIface: {
				"Adapter":   dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci0")),
				"Address":   dbus.MakeVariant("00:11:22:33:44:55"),
				"Name":      dbus.MakeVariant("Keyboard"),
				"Paired":    dbus.MakeVariant(false),
				"Trusted":   dbus.MakeVariant(false),
				"Connected": dbus.MakeVariant(false),
			},
		},
		"/org/bluez/hci0/dev_22_33_44_55_66_77": {
			bluezDeviceIface: {
				"Adapter": dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci0")),
				"Address": dbus.MakeVariant("22:33:44:55:66:77"),
				// No Name, no Alias -> fallback to Address
			},
		},
		// Device attached to unknown adapter should be ignored.
		"/org/bluez/hci9/dev_AA_AA_AA_AA_AA_AA": {
			bluezDeviceIface: {
				"Adapter": dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci9")),
				"Address": dbus.MakeVariant("AA:AA:AA:AA:AA:AA"),
			},
		},
	}

	adapters := parseManagedObjects(objs)
	if len(adapters) != 2 {
		t.Fatalf("len(adapters) = %d, want 2", len(adapters))
	}

	// Sorted by Name ascending: hci0 then hci1.
	a0, a1 := adapters[0], adapters[1]
	if a0.Name != "hci0" || a0.Alias != "Main Radio" || !a0.Powered || !a0.Pairable || !a0.Discoverable || a0.Discovering {
		t.Fatalf("unexpected adapter[0]: %+v", a0)
	}
	if a1.Name != "hci1" || a1.Alias != "hci1" || a1.Powered || !a1.Pairable || a1.Discoverable || !a1.Discovering {
		t.Fatalf("unexpected adapter[1]: %+v", a1)
	}
	if a1.Devices == nil || len(a1.Devices) != 0 {
		t.Fatalf("expected non-nil empty devices slice for hci1, got %#v", a1.Devices)
	}

	if len(a0.Devices) != 3 {
		t.Fatalf("len(a0.Devices) = %d, want 3", len(a0.Devices))
	}
	// Devices sorted by Address ascending.
	if a0.Devices[0].Address != "00:11:22:33:44:55" || a0.Devices[0].Alias != "Keyboard" || a0.Devices[0].Icon != "" || a0.Devices[0].BatteryPercentage != nil {
		t.Fatalf("unexpected device[0]: %+v", a0.Devices[0])
	}
	if a0.Devices[1].Address != "22:33:44:55:66:77" || a0.Devices[1].Alias != "22:33:44:55:66:77" {
		t.Fatalf("unexpected device[1]: %+v", a0.Devices[1])
	}
	d2 := a0.Devices[2]
	if d2.Address != "CC:DD:EE:FF:00:11" || d2.Name != "WH-1000XM5" || d2.Alias != "My Headphones" || d2.Icon != "audio-headset" || !d2.Paired || !d2.Trusted || !d2.Connected {
		t.Fatalf("unexpected device[2]: %+v", d2)
	}
	if d2.BatteryPercentage == nil || *d2.BatteryPercentage != 87 {
		t.Fatalf("unexpected battery percentage: %v", d2.BatteryPercentage)
	}
}

func TestParseManagedObjectsEmpty(t *testing.T) {
	t.Parallel()
	adapters := parseManagedObjects(nil)
	if adapters == nil || len(adapters) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", adapters)
	}
}

func TestObjectPathHelpers(t *testing.T) {
	t.Parallel()
	t.Run("adapterObjectPath", func(t *testing.T) {
		t.Parallel()
		got, err := adapterObjectPath("hci0")
		if err != nil || got != "/org/bluez/hci0" {
			t.Fatalf("got (%q, %v), want (/org/bluez/hci0, nil)", got, err)
		}
		for _, bad := range []string{"", "   ", ".", "..", "hci0/sub", "../hci0", "hci0..1"} {
			if _, err := adapterObjectPath(bad); err == nil {
				t.Fatalf("adapterObjectPath(%q): expected error", bad)
			}
		}
	})

	t.Run("deviceObjectPath", func(t *testing.T) {
		t.Parallel()
		got, err := deviceObjectPath("hci0", "aa:bb:cc:dd:ee:ff")
		if err != nil || got != "/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF" {
			t.Fatalf("got (%q, %v), want (/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF, nil)", got, err)
		}
		gotDash, err := deviceObjectPath("hci1", "01-23-45-67-89-ab")
		if err != nil || gotDash != "/org/bluez/hci1/dev_01_23_45_67_89_AB" {
			t.Fatalf("got (%q, %v), want (/org/bluez/hci1/dev_01_23_45_67_89_AB, nil)", gotDash, err)
		}
		for _, tc := range []struct {
			adapter string
			addr    string
		}{
			{"", "AA:BB:CC:DD:EE:FF"},
			{"hci0/bad", "AA:BB:CC:DD:EE:FF"},
			{"hci0", "not-a-mac"},
			{"hci0", "AA:BB:CC:DD:EE"},
			{"hci0", "AA:BB:CC:DD:EE:GG"},
			{"hci0", "AA:BB-CC:DD:EE:FF"},
		} {
			if _, err := deviceObjectPath(tc.adapter, tc.addr); err == nil {
				t.Fatalf("deviceObjectPath(%q, %q): expected error", tc.adapter, tc.addr)
			}
		}
	})

	t.Run("parseDevicePath", func(t *testing.T) {
		t.Parallel()
		adapter, mac := parseDevicePath("/org/bluez/hci0/dev_aa_bb_cc_dd_ee_ff")
		if adapter != "hci0" || mac != "AA:BB:CC:DD:EE:FF" {
			t.Fatalf("got (%q, %q), want (hci0, AA:BB:CC:DD:EE:FF)", adapter, mac)
		}
		for _, bad := range []dbus.ObjectPath{
			"",
			"/other/hci0/dev_AA_BB_CC_DD_EE_FF",
			"/org/bluez/hci0",
			"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF/extra",
			"/org/bluez/hci0/AA_BB_CC_DD_EE_FF",
			"/org/bluez/hci0/dev_INVALID",
			"/org/bluez/../dev_AA_BB_CC_DD_EE_FF",
		} {
			if a, m := parseDevicePath(bad); a != "" || m != "" {
				t.Fatalf("parseDevicePath(%q) = (%q, %q), want empty", bad, a, m)
			}
		}
	})
}

func TestBluezAgentFlows(t *testing.T) {
	t.Parallel()
	devPath := dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF")

	t.Run("RequestConfirmation accept", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		errCh := make(chan *dbus.Error, 1)
		go func() {
			errCh <- a.RequestConfirmation(devPath, 123456)
		}()

		req := <-a.reqCh
		if req.Kind != domain.BluetoothAuthConfirmPasskey || req.Adapter != "hci0" || req.Device != "AA:BB:CC:DD:EE:FF" || req.Passkey != 123456 {
			t.Fatalf("unexpected request: %+v", req)
		}
		req.Reply <- domain.BluetoothAuthResponse{Accepted: true}
		if derr := <-errCh; derr != nil {
			t.Fatalf("unexpected dbus error: %v", derr)
		}
	})

	t.Run("RequestConfirmation reject", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		errCh := make(chan *dbus.Error, 1)
		go func() {
			errCh <- a.RequestConfirmation(devPath, 654321)
		}()

		req := <-a.reqCh
		req.Reply <- domain.BluetoothAuthResponse{Accepted: false}
		derr := <-errCh
		if derr == nil || derr.Name != bluezErrRejected {
			t.Fatalf("got %v, want %s", derr, bluezErrRejected)
		}
	})

	t.Run("RequestPinCode accept", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		type result struct {
			pin string
			err *dbus.Error
		}
		resCh := make(chan result, 1)
		go func() {
			pin, err := a.RequestPinCode(devPath)
			resCh <- result{pin: pin, err: err}
		}()

		req := <-a.reqCh
		if req.Kind != domain.BluetoothAuthEnterPinCode {
			t.Fatalf("unexpected kind: %s", req.Kind)
		}
		req.Reply <- domain.BluetoothAuthResponse{Accepted: true, PinCode: "0000"}
		res := <-resCh
		if res.err != nil || res.pin != "0000" {
			t.Fatalf("got (%q, %v), want (0000, nil)", res.pin, res.err)
		}
	})

	t.Run("RequestPasskey accept and cancel", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		type result struct {
			key uint32
			err *dbus.Error
		}
		resCh := make(chan result, 1)
		go func() {
			key, err := a.RequestPasskey(devPath)
			resCh <- result{key: key, err: err}
		}()

		req := <-a.reqCh
		if req.Kind != domain.BluetoothAuthEnterPasskey {
			t.Fatalf("unexpected kind: %s", req.Kind)
		}
		req.Reply <- domain.BluetoothAuthResponse{Accepted: true, Passkey: 424242}
		res := <-resCh
		if res.err != nil || res.key != 424242 {
			t.Fatalf("got (%d, %v), want (424242, nil)", res.key, res.err)
		}

		resCh2 := make(chan result, 1)
		go func() {
			key, err := a.RequestPasskey(devPath)
			resCh2 <- result{key: key, err: err}
		}()

		req2 := <-a.reqCh
		req2.Reply <- domain.BluetoothAuthResponse{Canceled: true}
		res2 := <-resCh2
		if res2.err == nil || res2.err.Name != bluezErrCanceled {
			t.Fatalf("got %v, want %s", res2.err, bluezErrCanceled)
		}
	})

	t.Run("DisplayPinCode and DisplayPasskey", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		if derr := a.DisplayPinCode(devPath, "1234"); derr != nil {
			t.Fatalf("DisplayPinCode error: %v", derr)
		}
		req1 := <-a.reqCh
		if req1.Kind != domain.BluetoothAuthDisplayPinCode || req1.PinCode != "1234" || req1.Adapter != "hci0" || req1.Device != "AA:BB:CC:DD:EE:FF" {
			t.Fatalf("unexpected DisplayPinCode request: %+v", req1)
		}

		if derr := a.DisplayPasskey(devPath, 987654, 3); derr != nil {
			t.Fatalf("DisplayPasskey error: %v", derr)
		}
		req2 := <-a.reqCh
		if req2.Kind != domain.BluetoothAuthDisplayPasskey || req2.Passkey != 987654 || req2.Entered != 3 {
			t.Fatalf("unexpected DisplayPasskey request: %+v", req2)
		}
	})

	t.Run("auto-accept authorization methods", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		if derr := a.RequestAuthorization(devPath); derr != nil {
			t.Fatalf("RequestAuthorization error: %v", derr)
		}
		if derr := a.AuthorizeService(devPath, "0000110b-0000-1000-8000-00805f9b34fb"); derr != nil {
			t.Fatalf("AuthorizeService error: %v", derr)
		}
	})

	t.Run("concurrent Cancel unblocks pending requests", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()
		defer a.close()

		const waiters = 5
		var wg sync.WaitGroup
		errCh := make(chan *dbus.Error, waiters)
		for range waiters {
			wg.Go(func() {
				errCh <- a.RequestConfirmation(devPath, 111111)
			})
		}

		// Drain all requests so we know every waiter is blocked waiting on reply/cancelCh.
		for range waiters {
			select {
			case <-a.reqCh:
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for agent requests")
			}
		}

		if derr := a.Cancel(); derr != nil {
			t.Fatalf("Cancel error: %v", derr)
		}
		wg.Wait()
		close(errCh)

		for derr := range errCh {
			if derr == nil || derr.Name != bluezErrCanceled {
				t.Fatalf("got %v, want %s", derr, bluezErrCanceled)
			}
		}
	})

	t.Run("Release and close", func(t *testing.T) {
		t.Parallel()
		a := newBluezAgent()

		errCh := make(chan *dbus.Error, 1)
		go func() {
			errCh <- a.RequestConfirmation(devPath, 222222)
		}()
		<-a.reqCh

		if derr := a.Release(); derr != nil {
			t.Fatalf("Release error: %v", derr)
		}
		if derr := <-errCh; derr == nil || derr.Name != bluezErrCanceled {
			t.Fatalf("got %v, want %s", derr, bluezErrCanceled)
		}

		a.close()
		// Idempotent close & post-close calls should never panic.
		a.close()
		if derr := a.DisplayPinCode(devPath, "9999"); derr != nil {
			t.Fatalf("DisplayPinCode after close error: %v", derr)
		}
		if derr := a.RequestConfirmation(devPath, 333333); derr == nil || derr.Name != bluezErrCanceled {
			t.Fatalf("post-close RequestConfirmation = %v, want %s", derr, bluezErrCanceled)
		}
	})
}
