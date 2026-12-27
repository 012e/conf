package bluetooth

import (
	"fmt"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// BluetoothctlFactory returns the registry factory for BlueZ's bluetoothctl backend.
func BluetoothctlFactory(r execx.Runner) registry.Factory[domain.Bluetooth] {
	return registry.Factory[domain.Bluetooth]{
		Name:     "bluetoothctl",
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, "bluetoothctl"); !ok {
				return registry.Fail("bluetoothctl not found in PATH")
			}
			if _, err := r.Run("bluetoothctl", "show"); err != nil {
				return registry.Fail("bluetooth controller unavailable: " + err.Error())
			}
			return registry.OK("BlueZ controller available")
		},
		New: func() (domain.Bluetooth, error) {
			return &btBackend{r: r}, nil
		},
	}
}

type btBackend struct {
	r execx.Runner
}

var _ domain.Bluetooth = (*btBackend)(nil)

func (b *btBackend) Status() (domain.BluetoothStatus, error) {
	out, err := b.r.Run("bluetoothctl", "show")
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	st := domain.BluetoothStatus{Backend: "bluetoothctl"}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Controller ") {
			fields := strings.Fields(t)
			if len(fields) >= 2 {
				st.Controller = fields[1]
			}
		} else if strings.HasPrefix(t, "Name:") {
			st.Name = strings.TrimSpace(strings.TrimPrefix(t, "Name:"))
		} else if strings.HasPrefix(t, "Powered:") {
			st.Powered = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(t, "Powered:")), "yes")
		}
	}
	return st, nil
}

func (b *btBackend) SetPower(mode string) (domain.BluetoothStatus, error) {
	cur, err := b.Status()
	if err != nil {
		return cur, err
	}
	var arg string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "enable", "enabled":
		arg = "on"
	case "off", "disable", "disabled":
		arg = "off"
	case "", "toggle":
		if cur.Powered {
			arg = "off"
		} else {
			arg = "on"
		}
	default:
		return cur, fmt.Errorf("invalid bluetooth power mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("bluetoothctl", "power", arg); err != nil {
		return cur, err
	}
	return b.Status()
}
