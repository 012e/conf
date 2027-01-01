package bluetooth_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/bluetooth"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeRunner struct {
	bins  map[string]bool
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	if f.runFn == nil {
		return "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	return f.runFn(name, args...)
}

func showOutput(powered string) string {
	return "Controller AA:BB:CC:DD:EE:FF (public)\n\tName: host-bt\n\tPowered: " + powered + "\n"
}

func TestBluetoothctlProbe(t *testing.T) {
	t.Parallel()
	t.Run("missing binary", func(t *testing.T) {
		t.Parallel()
		if res := bluetooth.BluetoothctlFactory(&fakeRunner{}).Probe(); res.OK || res.Kind != registry.KindMissing || res.Tool != "bluetoothctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("controller unavailable", func(t *testing.T) {
		t.Parallel()
		f := bluetooth.BluetoothctlFactory(&fakeRunner{
			bins: map[string]bool{"bluetoothctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "", errors.New("no default controller")
			},
		})
		if res := f.Probe(); res.OK || res.Kind != registry.KindUnreachable || res.Tool != "bluetoothctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("available", func(t *testing.T) {
		t.Parallel()
		f := bluetooth.BluetoothctlFactory(&fakeRunner{
			bins: map[string]bool{"bluetoothctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return showOutput("yes"), nil
			},
		})
		if res := f.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})
}

func TestBluetoothctlStatus(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{
		bins: map[string]bool{"bluetoothctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			return showOutput("yes"), nil
		},
	}
	b, err := bluetooth.BluetoothctlFactory(r).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status(): %v", err)
	}
	if st.Backend != "bluetoothctl" || st.Controller != "AA:BB:CC:DD:EE:FF" || st.Name != "host-bt" || !st.Powered {
		t.Fatalf("unexpected status: %+v", st)
	}

	rErr := &fakeRunner{
		bins: map[string]bool{"bluetoothctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			return "", errors.New("show failed")
		},
	}
	bErr, _ := bluetooth.BluetoothctlFactory(rErr).New()
	if _, err := bErr.Status(); err == nil {
		t.Fatalf("expected error from Status()")
	}
}

func TestBluetoothctlSetPower(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		initial       bool
		mode          string
		wantArg       string
		wantPowered   bool
		wantShowCalls int
		wantErr       bool
	}{
		{name: "on", initial: false, mode: "on", wantArg: "on", wantPowered: true, wantShowCalls: 1},
		{name: "enable", initial: false, mode: "enable", wantArg: "on", wantPowered: true, wantShowCalls: 1},
		{name: "off", initial: true, mode: "off", wantArg: "off", wantPowered: false, wantShowCalls: 1},
		{name: "disable", initial: true, mode: "disable", wantArg: "off", wantPowered: false, wantShowCalls: 1},
		{name: "toggle from on", initial: true, mode: "toggle", wantArg: "off", wantPowered: false, wantShowCalls: 2},
		{name: "toggle from off", initial: false, mode: "toggle", wantArg: "on", wantPowered: true, wantShowCalls: 2},
		{name: "invalid", initial: false, mode: "invalid", wantShowCalls: 0, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			powered := tc.initial
			var gotArg string
			showCalls := 0
			r := &fakeRunner{
				bins: map[string]bool{"bluetoothctl": true},
				runFn: func(name string, args ...string) (string, error) {
					if name == "bluetoothctl" && len(args) == 1 && args[0] == "show" {
						showCalls++
						if powered {
							return showOutput("yes"), nil
						}
						return showOutput("no"), nil
					}
					if name == "bluetoothctl" && len(args) == 2 && args[0] == "power" {
						gotArg = args[1]
						powered = args[1] == "on"
						return "", nil
					}
					return "", errors.New("unexpected")
				},
			}
			b, err := bluetooth.BluetoothctlFactory(r).New()
			if err != nil {
				t.Fatalf("New(): %v", err)
			}
			st, err := b.SetPower(tc.mode)
			if showCalls != tc.wantShowCalls {
				t.Fatalf("SetPower(%q): showCalls=%d, want %d", tc.mode, showCalls, tc.wantShowCalls)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for mode %q", tc.mode)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetPower(%q): %v", tc.mode, err)
			}
			if gotArg != tc.wantArg || st.Powered != tc.wantPowered {
				t.Fatalf("SetPower(%q): arg=%q powered=%v, want arg=%q powered=%v", tc.mode, gotArg, st.Powered, tc.wantArg, tc.wantPowered)
			}
		})
	}
}

func newManager(t *testing.T, r *fakeRunner) domain.BluetoothManager {
	t.Helper()
	b, err := bluetooth.BluetoothctlFactory(r).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	mgr, ok := b.(domain.BluetoothManager)
	if !ok {
		t.Fatalf("expected backend to implement domain.BluetoothManager")
	}
	return mgr
}

func TestBluetoothctlListAdaptersMultiController(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{
		bins: map[string]bool{"bluetoothctl": true},
		runFn: func(name string, args ...string) (string, error) {
			if name != "bluetoothctl" {
				return "", errors.New("unexpected binary: " + name)
			}
			key := strings.Join(args, " ")
			switch key {
			case "list":
				return "Controller 11:22:33:44:55:66 aux-bt\nController AA:BB:CC:DD:EE:FF primary-bt [default]\n", nil
			case "show 11:22:33:44:55:66":
				return strings.Join([]string{
					"Controller 11:22:33:44:55:66 (public)",
					"\tName: aux-bt",
					"\tPowered: no",
					"\tPairable: no",
					"\tDiscoverable: no",
					"\tDiscovering: no",
				}, "\n"), nil
			case "show AA:BB:CC:DD:EE:FF":
				return strings.Join([]string{
					"Controller AA:BB:CC:DD:EE:FF (public)",
					"\tName: primary-bt",
					"\tAlias: Desk BT",
					"\tPowered: yes",
					"\tPairable: yes",
					"\tDiscoverable: no",
					"\tDiscovering: yes",
				}, "\n"), nil
			case "devices":
				return "Device DE:AD:BE:EF:00:01 WH-1000XM5\nDevice DE:AD:BE:EF:00:02\n", nil
			case "info DE:AD:BE:EF:00:01":
				return strings.Join([]string{
					"Device DE:AD:BE:EF:00:01 (public)",
					"\tName: WH-1000XM5",
					"\tAlias: My Headphones",
					"\tIcon: audio-headset",
					"\tPaired: yes",
					"\tTrusted: yes",
					"\tConnected: yes",
					"\tBattery Percentage: 0x64 (100)",
				}, "\n"), nil
			case "info DE:AD:BE:EF:00:02":
				return "", errors.New("info failed")
			default:
				return "", errors.New("unexpected args: " + key)
			}
		},
	}

	mgr := newManager(t, r)
	adapters, err := mgr.ListAdapters(context.Background())
	if err != nil {
		t.Fatalf("ListAdapters(): %v", err)
	}
	if len(adapters) != 2 {
		t.Fatalf("len(adapters)=%d, want 2", len(adapters))
	}

	aux := adapters[0]
	if aux.Address != "11:22:33:44:55:66" || aux.Name != "aux-bt" || aux.Alias != "aux-bt" || aux.Powered {
		t.Fatalf("unexpected aux adapter: %+v", aux)
	}
	if aux.Devices == nil || len(aux.Devices) != 0 {
		t.Fatalf("expected empty non-nil devices on aux adapter, got %#v", aux.Devices)
	}

	primary := adapters[1]
	if primary.Address != "AA:BB:CC:DD:EE:FF" || primary.Name != "primary-bt" || primary.Alias != "Desk BT" {
		t.Fatalf("unexpected primary adapter identity: %+v", primary)
	}
	if !primary.Powered || !primary.Pairable || primary.Discoverable || !primary.Discovering {
		t.Fatalf("unexpected primary adapter flags: %+v", primary)
	}
	if len(primary.Devices) != 2 {
		t.Fatalf("len(primary.Devices)=%d, want 2", len(primary.Devices))
	}

	d0 := primary.Devices[0]
	if d0.Address != "DE:AD:BE:EF:00:01" || d0.Name != "WH-1000XM5" || d0.Alias != "My Headphones" || d0.Icon != "audio-headset" {
		t.Fatalf("unexpected device 0 metadata: %+v", d0)
	}
	if !d0.Paired || !d0.Trusted || !d0.Connected {
		t.Fatalf("unexpected device 0 flags: %+v", d0)
	}
	if d0.BatteryPercentage == nil || *d0.BatteryPercentage != 100 {
		t.Fatalf("expected BatteryPercentage=100, got %v", d0.BatteryPercentage)
	}

	d1 := primary.Devices[1]
	if d1.Address != "DE:AD:BE:EF:00:02" || d1.Alias != "DE:AD:BE:EF:00:02" {
		t.Fatalf("unexpected fallback device 1: %+v", d1)
	}
}

func TestBluetoothctlListAdaptersFallbackAndDevicesError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		listOut   string
		listErr   error
		deviceErr error
	}{
		{name: "list error", listErr: errors.New("list unsupported")},
		{name: "empty list output", listOut: "\n"},
		{name: "devices error non-fatal", listErr: errors.New("list unsupported"), deviceErr: errors.New("no devices")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &fakeRunner{
				bins: map[string]bool{"bluetoothctl": true},
				runFn: func(_ string, args ...string) (string, error) {
					key := strings.Join(args, " ")
					switch key {
					case "list":
						return tc.listOut, tc.listErr
					case "show":
						return showOutput("yes") + "\tPairable: yes\n\tDiscoverable: yes\n\tDiscovering: no\n", nil
					case "devices":
						if tc.deviceErr != nil {
							return "", tc.deviceErr
						}
						return "Device 00:11:22:33:44:55 Mouse\n", nil
					case "info 00:11:22:33:44:55":
						return "Device 00:11:22:33:44:55\n\tName: Mouse\n\tPaired: yes\n\tTrusted: no\n\tConnected: no\n\tBattery Percentage: 0x32 (50)\n", nil
					default:
						return "", errors.New("unexpected args: " + key)
					}
				},
			}
			mgr := newManager(t, r)
			adapters, err := mgr.ListAdapters(context.Background())
			if err != nil {
				t.Fatalf("ListAdapters(): %v", err)
			}
			if len(adapters) != 1 {
				t.Fatalf("len(adapters)=%d, want 1", len(adapters))
			}
			a := adapters[0]
			if a.Address != "AA:BB:CC:DD:EE:FF" || a.Name != "host-bt" || a.Alias != "host-bt" {
				t.Fatalf("unexpected adapter: %+v", a)
			}
			if !a.Powered || !a.Pairable || !a.Discoverable || a.Discovering {
				t.Fatalf("unexpected flags: %+v", a)
			}
			if tc.deviceErr != nil {
				if a.Devices == nil || len(a.Devices) != 0 {
					t.Fatalf("expected empty non-nil Devices slice, got %#v", a.Devices)
				}
				return
			}
			if len(a.Devices) != 1 || a.Devices[0].Alias != "Mouse" || a.Devices[0].BatteryPercentage == nil || *a.Devices[0].BatteryPercentage != 50 {
				t.Fatalf("unexpected devices: %+v", a.Devices)
			}
		})
	}
}

func TestBluetoothctlManagerMutations(t *testing.T) {
	t.Parallel()
	const (
		adapterMAC = "AA:BB:CC:DD:EE:FF"
		deviceMAC  = "11:22:33:44:55:66"
	)

	cases := []struct {
		name     string
		call     func(ctx context.Context, mgr domain.BluetoothManager) error
		wantCmds [][]string
	}{
		{
			name: "SetAdapterPower on with MAC",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetAdapterPower(ctx, adapterMAC, true)
			},
			wantCmds: [][]string{{"select", adapterMAC}, {"power", "on"}},
		},
		{
			name: "SetAdapterPower off without MAC",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetAdapterPower(ctx, "hci0", false)
			},
			wantCmds: [][]string{{"power", "off"}},
		},
		{
			name:     "SetAdapterPairable on",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.SetAdapterPairable(ctx, "", true) },
			wantCmds: [][]string{{"pairable", "on"}},
		},
		{
			name: "SetAdapterPairable off",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetAdapterPairable(ctx, adapterMAC, false)
			},
			wantCmds: [][]string{{"select", adapterMAC}, {"pairable", "off"}},
		},
		{
			name: "SetAdapterDiscoverable on",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetAdapterDiscoverable(ctx, "", true)
			},
			wantCmds: [][]string{{"discoverable", "on"}},
		},
		{
			name: "SetAdapterDiscoverable off",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetAdapterDiscoverable(ctx, "", false)
			},
			wantCmds: [][]string{{"discoverable", "off"}},
		},
		{
			name:     "StartDiscovery",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.StartDiscovery(ctx, adapterMAC) },
			wantCmds: [][]string{{"select", adapterMAC}, {"--timeout", "5", "scan", "on"}},
		},
		{
			name:     "StopDiscovery",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.StopDiscovery(ctx, "") },
			wantCmds: [][]string{{"scan", "off"}},
		},
		{
			name:     "ConnectDevice",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.ConnectDevice(ctx, "", deviceMAC) },
			wantCmds: [][]string{{"connect", deviceMAC}},
		},
		{
			name: "DisconnectDevice",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.DisconnectDevice(ctx, "", deviceMAC)
			},
			wantCmds: [][]string{{"disconnect", deviceMAC}},
		},
		{
			name:     "PairDevice",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.PairDevice(ctx, "", deviceMAC) },
			wantCmds: [][]string{{"pair", deviceMAC}},
		},
		{
			name:     "RemoveDevice",
			call:     func(ctx context.Context, m domain.BluetoothManager) error { return m.RemoveDevice(ctx, "", deviceMAC) },
			wantCmds: [][]string{{"remove", deviceMAC}},
		},
		{
			name: "SetDeviceTrusted true",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetDeviceTrusted(ctx, "", deviceMAC, true)
			},
			wantCmds: [][]string{{"trust", deviceMAC}},
		},
		{
			name: "SetDeviceTrusted false",
			call: func(ctx context.Context, m domain.BluetoothManager) error {
				return m.SetDeviceTrusted(ctx, "", deviceMAC, false)
			},
			wantCmds: [][]string{{"untrust", deviceMAC}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got [][]string
			r := &fakeRunner{
				bins: map[string]bool{"bluetoothctl": true},
				runFn: func(name string, args ...string) (string, error) {
					if name != "bluetoothctl" {
						return "", errors.New("unexpected binary: " + name)
					}
					cp := slices.Clone(args)
					got = append(got, cp)
					return "", nil
				},
			}
			mgr := newManager(t, r)
			if err := tc.call(context.Background(), mgr); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.wantCmds) {
				t.Fatalf("got commands %v, want %v", got, tc.wantCmds)
			}
			for i := range got {
				if !slices.Equal(got[i], tc.wantCmds[i]) {
					t.Fatalf("cmd[%d]=%v, want %v", i, got[i], tc.wantCmds[i])
				}
			}
		})
	}
}

func TestBluetoothctlSetDeviceAliasError(t *testing.T) {
	t.Parallel()
	var ran bool
	r := &fakeRunner{
		bins: map[string]bool{"bluetoothctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			ran = true
			return "", nil
		},
	}
	mgr := newManager(t, r)
	err := mgr.SetDeviceAlias(context.Background(), "", "11:22:33:44:55:66", "My Speaker")
	if err == nil {
		t.Fatalf("expected error from SetDeviceAlias")
	}
	if !strings.Contains(err.Error(), "renaming devices requires the bluez D-Bus backend") {
		t.Fatalf("unexpected error message: %v", err)
	}
	if ran {
		t.Fatalf("SetDeviceAlias must not invoke bluetoothctl")
	}
}

func TestBluetoothctlConnectDeviceErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		runErr error
		want   error
	}{
		{
			name:   "page timeout",
			runErr: errors.New("bluetoothctl connect 11:22:33:44:55:66: exit status 1: Attempting to connect to 11:22:33:44:55:66\nFailed to connect: org.bluez.Error.Failed br-connection-page-timeout"),
			want:   domain.ErrBluetoothDeviceUnreachable,
		},
		{
			name:   "profile unavailable",
			runErr: errors.New("bluetoothctl connect 11:22:33:44:55:66: exit status 1: Failed to connect: org.bluez.Error.Failed br-connection-profile-unavailable"),
			want:   domain.ErrBluetoothProfileUnavailable,
		},
		{
			name:   "device not available",
			runErr: errors.New("bluetoothctl connect 11:22:33:44:55:66: exit status 1: Device 11:22:33:44:55:66 not available"),
			want:   domain.ErrBluetoothDeviceNotFound,
		},
		{
			name:   "command timed out",
			runErr: errors.New("command timed out after 3s: bluetoothctl connect 11:22:33:44:55:66"),
			want:   domain.ErrBluetoothDeviceUnreachable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &fakeRunner{
				bins: map[string]bool{"bluetoothctl": true},
				runFn: func(_ string, _ ...string) (string, error) {
					return "", tc.runErr
				},
			}
			mgr := newManager(t, r)
			err := mgr.ConnectDevice(context.Background(), "", "11:22:33:44:55:66")
			if !errors.Is(err, tc.want) {
				t.Fatalf("ConnectDevice() error = %q, want sentinel %q", err, tc.want)
			}
		})
	}
}
