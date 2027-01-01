package bluetooth

import (
	"context"
	"errors"
	"strconv"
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
				return registry.Missing("bluetoothctl")
			}
			if _, err := r.Run(backendName, "show"); err != nil {
				return registry.Unreachable("bluetoothctl", "bluetooth controller unavailable: "+err.Error())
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

var (
	_ domain.Bluetooth        = (*btBackend)(nil)
	_ domain.BluetoothManager = (*btBackend)(nil)
)

func (b *btBackend) Status() (domain.BluetoothStatus, error) {
	out, err := b.r.Run(backendName, "show")
	if err != nil {
		return domain.BluetoothStatus{}, err
	}
	st := domain.BluetoothStatus{Backend: backendName}
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Controller "):
			fields := strings.Fields(t)
			if len(fields) >= 2 {
				st.Controller = fields[1]
			}
		case strings.HasPrefix(t, "Name:"):
			st.Name = strings.TrimSpace(strings.TrimPrefix(t, "Name:"))
		case strings.HasPrefix(t, "Powered:"):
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
	const offArg = "off"
	var arg string
	var cur domain.BluetoothStatus
	switch parsed {
	case domain.SwitchOn:
		arg = "on"
	case domain.SwitchOff:
		arg = offArg
	case domain.SwitchToggle:
		cur, err = b.Status()
		if err != nil {
			return cur, err
		}
		if cur.Powered {
			arg = offArg
		} else {
			arg = "on"
		}
	}
	if _, err := b.r.Run(backendName, "power", arg); err != nil {
		return cur, err
	}
	return b.Status()
}

type btControllerEntry struct {
	address   string
	name      string
	isDefault bool
}

type btDeviceEntry struct {
	address string
	name    string
}

func (b *btBackend) ListAdapters(ctx context.Context) ([]domain.BluetoothAdapter, error) {
	var controllers []btControllerEntry
	if listOut, err := execx.RunContext(ctx, b.r, backendName, "list"); err == nil {
		controllers = parseControllers(listOut)
	}

	adapters := make([]domain.BluetoothAdapter, 0, max(len(controllers), 1))
	defaultIdx := 0

	if len(controllers) == 0 {
		showOut, err := execx.RunContext(ctx, b.r, backendName, "show")
		if err != nil {
			return nil, err
		}
		adapter := parseAdapterShow(showOut, "", "")
		adapters = append(adapters, adapter)
	} else {
		for i, ctrl := range controllers {
			if ctrl.isDefault {
				defaultIdx = i
			}
			showOut, err := execx.RunContext(ctx, b.r, backendName, "show", ctrl.address)
			if err != nil {
				return nil, err
			}
			adapter := parseAdapterShow(showOut, ctrl.address, ctrl.name)
			adapters = append(adapters, adapter)
		}
	}

	devices := b.listDevices(ctx)
	adapters[defaultIdx].Devices = devices
	return adapters, nil
}

func (b *btBackend) listDevices(ctx context.Context) []domain.BluetoothDevice {
	out, err := execx.RunContext(ctx, b.r, backendName, "devices")
	if err != nil {
		return []domain.BluetoothDevice{}
	}
	entries := parseDevices(out)
	devices := make([]domain.BluetoothDevice, 0, len(entries))
	for _, entry := range entries {
		infoOut, err := execx.RunContext(ctx, b.r, backendName, "info", entry.address)
		if err != nil {
			alias := entry.name
			if alias == "" {
				alias = entry.address
			}
			devices = append(devices, domain.BluetoothDevice{
				Address: entry.address,
				Name:    entry.name,
				Alias:   alias,
			})
			continue
		}
		devices = append(devices, parseDeviceInfo(infoOut, entry.address, entry.name))
	}
	return devices
}

func (b *btBackend) selectAdapter(ctx context.Context, adapter string) error {
	if domain.IsBluetoothMACAlias(adapter) {
		if _, err := execx.RunContext(ctx, b.r, backendName, "select", adapter); err != nil {
			return err
		}
	}
	return nil
}

func (b *btBackend) SetAdapterPower(ctx context.Context, adapter string, on bool) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "power", boolOnOff(on))
	return err
}

func (b *btBackend) SetAdapterPairable(ctx context.Context, adapter string, on bool) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "pairable", boolOnOff(on))
	return err
}

func (b *btBackend) SetAdapterDiscoverable(ctx context.Context, adapter string, on bool) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "discoverable", boolOnOff(on))
	return err
}

func (b *btBackend) StartDiscovery(ctx context.Context, adapter string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "--timeout", "5", "scan", "on")
	return err
}

func (b *btBackend) StopDiscovery(ctx context.Context, adapter string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "scan", string(domain.SwitchOff))
	return err
}

func (b *btBackend) ConnectDevice(ctx context.Context, adapter, address string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return domain.ClassifyBluetoothConnectError(err)
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "connect", address)
	return domain.ClassifyBluetoothConnectError(err)
}

func (b *btBackend) DisconnectDevice(ctx context.Context, adapter, address string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "disconnect", address)
	return err
}

func (b *btBackend) PairDevice(ctx context.Context, adapter, address string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "pair", address)
	return err
}

func (b *btBackend) RemoveDevice(ctx context.Context, adapter, address string) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	_, err := execx.RunContext(ctx, b.r, backendName, "remove", address)
	return err
}

func (b *btBackend) SetDeviceTrusted(ctx context.Context, adapter, address string, trusted bool) error {
	if err := b.selectAdapter(ctx, adapter); err != nil {
		return err
	}
	cmd := "untrust"
	if trusted {
		cmd = "trust"
	}
	_, err := execx.RunContext(ctx, b.r, backendName, cmd, address)
	return err
}

func (b *btBackend) SetDeviceAlias(_ context.Context, _, _, _ string) error {
	return errors.New("renaming devices requires the bluez D-Bus backend")
}

func boolOnOff(on bool) string {
	if on {
		return "on"
	}
	return string(domain.SwitchOff)
}

func parseControllers(out string) []btControllerEntry {
	var controllers []btControllerEntry
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "Controller ") {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) < 2 {
			continue
		}
		entry := btControllerEntry{address: fields[1]}
		nameFields := fields[2:]
		if len(nameFields) > 0 && nameFields[len(nameFields)-1] == "[default]" {
			entry.isDefault = true
			nameFields = nameFields[:len(nameFields)-1]
		}
		entry.name = strings.Join(nameFields, " ")
		controllers = append(controllers, entry)
	}
	return controllers
}

func parseAdapterShow(out, fallbackAddr, fallbackName string) domain.BluetoothAdapter {
	adapter := domain.BluetoothAdapter{
		Address: fallbackAddr,
		Name:    fallbackName,
		Devices: []domain.BluetoothDevice{},
	}
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Controller "):
			fields := strings.Fields(t)
			if len(fields) >= 2 && adapter.Address == "" {
				adapter.Address = fields[1]
			}
		case strings.HasPrefix(t, "Name:"):
			adapter.Name = strings.TrimSpace(strings.TrimPrefix(t, "Name:"))
		case strings.HasPrefix(t, "Alias:"):
			adapter.Alias = strings.TrimSpace(strings.TrimPrefix(t, "Alias:"))
		case strings.HasPrefix(t, "Powered:"):
			adapter.Powered = parseYes(strings.TrimPrefix(t, "Powered:"))
		case strings.HasPrefix(t, "Pairable:"):
			adapter.Pairable = parseYes(strings.TrimPrefix(t, "Pairable:"))
		case strings.HasPrefix(t, "Discoverable:"):
			adapter.Discoverable = parseYes(strings.TrimPrefix(t, "Discoverable:"))
		case strings.HasPrefix(t, "Discovering:"):
			adapter.Discovering = parseYes(strings.TrimPrefix(t, "Discovering:"))
		}
	}
	if adapter.Name == "" {
		adapter.Name = adapter.Address
	}
	if adapter.Alias == "" {
		adapter.Alias = adapter.Name
	}
	return adapter
}

func parseDevices(out string) []btDeviceEntry {
	var devices []btDeviceEntry
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "Device ") {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) < 2 {
			continue
		}
		devices = append(devices, btDeviceEntry{
			address: fields[1],
			name:    strings.Join(fields[2:], " "),
		})
	}
	return devices
}

func parseDeviceInfo(out, fallbackAddr, fallbackName string) domain.BluetoothDevice {
	dev := domain.BluetoothDevice{
		Address: fallbackAddr,
		Name:    fallbackName,
	}
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Device "):
			fields := strings.Fields(t)
			if len(fields) >= 2 && dev.Address == "" {
				dev.Address = fields[1]
			}
		case strings.HasPrefix(t, "Name:"):
			dev.Name = strings.TrimSpace(strings.TrimPrefix(t, "Name:"))
		case strings.HasPrefix(t, "Alias:"):
			dev.Alias = strings.TrimSpace(strings.TrimPrefix(t, "Alias:"))
		case strings.HasPrefix(t, "Icon:"):
			dev.Icon = strings.TrimSpace(strings.TrimPrefix(t, "Icon:"))
		case strings.HasPrefix(t, "Paired:"):
			dev.Paired = parseYes(strings.TrimPrefix(t, "Paired:"))
		case strings.HasPrefix(t, "Trusted:"):
			dev.Trusted = parseYes(strings.TrimPrefix(t, "Trusted:"))
		case strings.HasPrefix(t, "Connected:"):
			dev.Connected = parseYes(strings.TrimPrefix(t, "Connected:"))
		case strings.HasPrefix(t, "Battery Percentage:"):
			dev.BatteryPercentage = parseBatteryPercentage(strings.TrimSpace(strings.TrimPrefix(t, "Battery Percentage:")))
		}
	}
	if dev.Alias == "" {
		dev.Alias = dev.Name
	}
	if dev.Alias == "" {
		dev.Alias = dev.Address
	}
	return dev
}

func parseYes(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "yes")
}

func parseBatteryPercentage(val string) *int {
	start := strings.IndexByte(val, '(')
	end := strings.LastIndexByte(val, ')')
	if start == -1 || end <= start+1 {
		return nil
	}
	pct, err := strconv.Atoi(strings.TrimSpace(val[start+1 : end]))
	if err != nil {
		return nil
	}
	return &pct
}
