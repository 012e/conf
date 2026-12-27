package bluetooth_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/bluetooth"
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
	t.Run("missing binary", func(t *testing.T) {
		if res := bluetooth.BluetoothctlFactory(&fakeRunner{}).Probe(); res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("controller unavailable", func(t *testing.T) {
		f := bluetooth.BluetoothctlFactory(&fakeRunner{
			bins: map[string]bool{"bluetoothctl": true},
			runFn: func(name string, args ...string) (string, error) {
				return "", errors.New("no default controller")
			},
		})
		if res := f.Probe(); res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("available", func(t *testing.T) {
		f := bluetooth.BluetoothctlFactory(&fakeRunner{
			bins: map[string]bool{"bluetoothctl": true},
			runFn: func(name string, args ...string) (string, error) {
				return showOutput("yes"), nil
			},
		})
		if res := f.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})
}

func TestBluetoothctlStatus(t *testing.T) {
	r := &fakeRunner{
		bins: map[string]bool{"bluetoothctl": true},
		runFn: func(name string, args ...string) (string, error) {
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
		runFn: func(name string, args ...string) (string, error) {
			return "", errors.New("show failed")
		},
	}
	bErr, _ := bluetooth.BluetoothctlFactory(rErr).New()
	if _, err := bErr.Status(); err == nil {
		t.Fatalf("expected error from Status()")
	}
}

func TestBluetoothctlSetPower(t *testing.T) {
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
