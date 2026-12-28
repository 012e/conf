package bluetooth

import (
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "bluetoothctl"

// BluetoothctlFactory returns the registry factory for BlueZ's bluetoothctl backend.
func BluetoothctlFactory(r execx.Runner) registry.Factory[domain.Bluetooth] {
	return registry.Factory[domain.Bluetooth]{
		Name:     backendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Fail("bluetoothctl not found in PATH")
			}
			if _, err := r.Run(backendName, "show"); err != nil {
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
	out, err := b.r.Run(backendName, "show")
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	st := domain.BluetoothStatus{Backend: backendName}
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
	parsed, err := domain.ParseSwitchMode(mode, "bluetooth power")
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	var arg string
	var cur domain.BluetoothStatus
	switch parsed {
	case domain.SwitchOn:
		arg = "on"
	case domain.SwitchOff:
		arg = "off"
	case domain.SwitchToggle:
		cur, err = b.Status()
		if err != nil {
			return cur, err
		}
		if cur.Powered {
			arg = "off"
		} else {
			arg = "on"
		}
	}
	if _, err := b.r.Run(backendName, "power", arg); err != nil {
		return cur, err
	}
	return b.Status()
}
