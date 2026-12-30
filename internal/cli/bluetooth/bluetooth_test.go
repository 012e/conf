package bluetooth_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/bluetooth"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeBT struct {
	powered  bool
	lastMode string
}

func (f *fakeBT) Status() (domain.BluetoothStatus, error) {
	return domain.BluetoothStatus{Backend: "fake", Powered: f.powered}, nil
}
func (f *fakeBT) SetPower(mode string) (domain.BluetoothStatus, error) {
	f.lastMode = mode
	switch mode {
	case "on":
		f.powered = true
	case "off":
		f.powered = false
	case "toggle":
		f.powered = !f.powered
	}
	return domain.BluetoothStatus{Backend: "fake", Powered: f.powered}, nil
}

func newBTEnv(fb *fakeBT, jsonOut bool) (*cli.Env, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Bluetooth]("bluetooth")
	reg.Register(registry.Factory[domain.Bluetooth]{
		Name: "fake",
		New:  func() (domain.Bluetooth, error) { return fb, nil },
	})
	return &cli.Env{
		Config:     config.Default(),
		Stdout:     &stdout,
		Stderr:     &stderr,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		Bluetooth:  reg,
	}, &stdout
}

func TestBluetoothGetRejectsArgs(t *testing.T) {
	t.Parallel()
	env, _ := newBTEnv(&fakeBT{powered: true}, false)
	cmd := bluetooth.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"get", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected bluetooth get to reject positional args")
	}
}

func TestBluetoothSwitchCommands(t *testing.T) {
	t.Parallel()
	fb := &fakeBT{powered: false}
	for _, tc := range []struct {
		arg      string
		wantMode string
		wantPow  bool
	}{
		{"get", "", false},
		{"on", "on", true},
		{"toggle", "toggle", false},
		{"off", "off", false},
	} {
		env, stdout := newBTEnv(fb, true)
		cmd := bluetooth.New(env)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{tc.arg})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("bluetooth %s failed: %v", tc.arg, err)
		}
		if tc.wantMode != "" && fb.lastMode != tc.wantMode {
			t.Errorf("bluetooth %s: lastMode=%q, want %q", tc.arg, fb.lastMode, tc.wantMode)
		}
		var st domain.BluetoothStatus
		if err := json.Unmarshal(stdout.Bytes(), &st); err != nil {
			t.Fatalf("bluetooth %s invalid JSON %q: %v", tc.arg, stdout.String(), err)
		}
		if st.Powered != tc.wantPow {
			t.Errorf("bluetooth %s: powered=%v, want %v", tc.arg, st.Powered, tc.wantPow)
		}
	}
}
