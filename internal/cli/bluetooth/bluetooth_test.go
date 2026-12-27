package bluetooth_test

import (
	"bytes"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/bluetooth"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeBT struct{}

func (fakeBT) Status() (domain.BluetoothStatus, error) {
	return domain.BluetoothStatus{Backend: "fake", Powered: true}, nil
}
func (fakeBT) SetPower(string) (domain.BluetoothStatus, error) {
	return domain.BluetoothStatus{Backend: "fake", Powered: true}, nil
}

func TestBluetoothPowerGetRejectsArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Bluetooth]("bluetooth")
	reg.Register(registry.Factory[domain.Bluetooth]{
		Name: "fake",
		New:  func() (domain.Bluetooth, error) { return fakeBT{}, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Bluetooth: reg,
	}

	cmd := bluetooth.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"power", "get", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected bluetooth power get to reject positional args")
	}
}
