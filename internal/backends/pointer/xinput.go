package pointer

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	backendName = "xinput"

	propDeviceEnabled  = "Device Enabled"
	propAccelSpeed     = "libinput Accel Speed"
	propAccelProfile   = "libinput Accel Profile Enabled"
	propNaturalScroll  = "libinput Natural Scrolling Enabled"
	propLeftHanded     = "libinput Left Handed Enabled"
	propTappingEnabled = "libinput Tapping Enabled"
)

var (
	reXinputDev  = regexp.MustCompile(`^(.*?)\s+id=(\d+)\s+\[(?:(master|slave)\s+(pointer|keyboard)(?:\s+\(\d+\))?|floating\s+slave)\]`)
	reXinputProp = regexp.MustCompile(`^(.+?)\s+\((\d+)\):\s*(.*)$`)
)

// XinputFactory returns the registry factory for X11 pointer device control (xinput).
func XinputFactory(r execx.Runner) registry.Factory[domain.Pointer] {
	return XinputFactoryWithEnv(r, os.Getenv)
}

// XinputFactoryWithEnv returns the registry factory for X11 pointer device control using the given env lookup.
func XinputFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Pointer] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Pointer]{
		Name:     backendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Fail("xinput not found in PATH")
			}
			return registry.OK("X11 session with xinput")
		},
		New: func() (domain.Pointer, error) {
			return &xinputBackend{r: r}, nil
		},
	}
}

type xinputBackend struct {
	r execx.Runner
}

var (
	_ domain.Pointer             = (*xinputBackend)(nil)
	_ domain.PointerDeviceLister = (*xinputBackend)(nil)
	_ domain.PointerOptions      = (*xinputBackend)(nil)
)

func isTouchpadName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(lower, "touchpad") || strings.Contains(lower, "trackpad")
}

// ParseXinputList parses `xinput list` output into PointerDevice entries with stable names.
func ParseXinputList(out string) []domain.PointerDevice {
	var devices []domain.PointerDevice
	for raw := range strings.SplitSeq(out, "\n") {
		clean := strings.TrimLeft(raw, "⎡⎜⎣↳∼~ \t")
		clean = strings.TrimSpace(clean)
		m := reXinputDev.FindStringSubmatch(clean)
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		role, kind := m[3], m[4]
		if role == "" {
			role = xinputRoleSlave
			kind = "floating"
		} else if kind == "pointer" && isTouchpadName(name) {
			kind = "touchpad"
		}
		devices = append(devices, domain.PointerDevice{
			Name: name,
			ID:   m[2],
			Role: role,
			Kind: kind,
		})
	}
	return devices
}

// XinputProp is a parsed property from `xinput list-props` output.
type XinputProp struct {
	Name  string
	ID    string
	Value string
}

// ParseXinputProps parses `xinput list-props <id>` output.
func ParseXinputProps(out string) []XinputProp {
	var props []XinputProp
	for raw := range strings.SplitSeq(out, "\n") {
		line := strings.TrimSpace(raw)
		m := reXinputProp.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		props = append(props, XinputProp{
			Name:  strings.TrimSpace(m[1]),
			ID:    m[2],
			Value: strings.TrimSpace(m[3]),
		})
	}
	return props
}

func (b *xinputBackend) listAllDevices() ([]domain.PointerDevice, error) {
	out, err := b.r.Run(backendName, "list")
	if err != nil {
		return nil, err
	}
	return ParseXinputList(out), nil
}

// ListDevices lists pointer devices (filtering out keyboard entries).
func (b *xinputBackend) ListDevices() ([]domain.PointerDevice, error) {
	all, err := b.listAllDevices()
	if err != nil {
		return nil, err
	}
	var out []domain.PointerDevice
	for _, d := range all {
		if d.Kind == "keyboard" {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

// MatchPointerDevice resolves a device by exact ID, exact Name, or case-insensitive substring (preferring non-XTEST slave devices).
func MatchPointerDevice(devices []domain.PointerDevice, query string) (domain.PointerDevice, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return domain.PointerDevice{}, fmt.Errorf("empty device query")
	}
	for _, d := range devices {
		if d.ID == q || d.Name == q {
			return d, nil
		}
	}
	ql := strings.ToLower(q)
	var matches []domain.PointerDevice
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), ql) {
			matches = append(matches, d)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		var slaves []domain.PointerDevice
		for _, m := range matches {
			if m.Role == xinputRoleSlave && !strings.Contains(strings.ToLower(m.Name), "xtest") {
				slaves = append(slaves, m)
			}
		}
		if len(slaves) == 1 {
			return slaves[0], nil
		}
		var names []string
		for _, m := range matches {
			names = append(names, fmt.Sprintf("%s [id=%s]", m.Name, m.ID))
		}
		return domain.PointerDevice{}, fmt.Errorf("ambiguous pointer device %q; matches: %s", q, strings.Join(names, ", "))
	}
	return domain.PointerDevice{}, fmt.Errorf("pointer device %q not found", q)
}

const xinputRoleSlave = "slave"

func (b *xinputBackend) resolveTargetDevice(deviceQuery string, preferTouchpad bool) (domain.PointerDevice, error) {
	devs, err := b.listAllDevices()
	if err != nil {
		return domain.PointerDevice{}, err
	}
	if strings.TrimSpace(deviceQuery) != "" {
		return MatchPointerDevice(devs, deviceQuery)
	}
	if preferTouchpad {
		var candidates []domain.PointerDevice
		for _, d := range devs {
			if d.Role == xinputRoleSlave && !strings.Contains(strings.ToLower(d.Name), "xtest") &&
				(d.Kind == "touchpad" || isTouchpadName(d.Name)) {
				candidates = append(candidates, d)
			}
		}
		if len(candidates) == 1 {
			return candidates[0], nil
		}
		if len(candidates) == 0 {
			return domain.PointerDevice{}, fmt.Errorf("no touchpad device found; specify one with --device or set [defaults].touchpad in config")
		}
		var names []string
		for _, c := range candidates {
			names = append(names, fmt.Sprintf("%s [id=%s]", c.Name, c.ID))
		}
		return domain.PointerDevice{}, fmt.Errorf("multiple touchpad devices found (%s); specify one with --device or set [defaults].touchpad in config", strings.Join(names, ", "))
	}

	var candidates []domain.PointerDevice
	for _, d := range devs {
		if d.Role == xinputRoleSlave && d.Kind != "keyboard" && !strings.Contains(strings.ToLower(d.Name), "xtest") {
			candidates = append(candidates, d)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) == 0 {
		return domain.PointerDevice{}, fmt.Errorf("no pointer device found; specify one with --device or set [defaults].pointer in config")
	}
	var names []string
	for _, c := range candidates {
		names = append(names, fmt.Sprintf("%s [id=%s]", c.Name, c.ID))
	}
	return domain.PointerDevice{}, fmt.Errorf("multiple pointer devices found (%s); specify one with --device or set [defaults].pointer in config", strings.Join(names, ", "))
}

func matchProp(props []XinputProp, name string) (XinputProp, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, p := range props {
		if strings.ToLower(p.Name) == n {
			return p, nil
		}
	}
	var matches []XinputProp
	for _, p := range props {
		if strings.Contains(strings.ToLower(p.Name), n) {
			matches = append(matches, p)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		var names []string
		for _, m := range matches {
			names = append(names, m.Name)
		}
		return XinputProp{}, fmt.Errorf("ambiguous option %q; matches: %s", name, strings.Join(names, ", "))
	}
	return XinputProp{}, fmt.Errorf("option %q not found", name)
}

func (b *xinputBackend) listDeviceProps(dev domain.PointerDevice) ([]XinputProp, error) {
	out, err := b.r.Run(backendName, "list-props", dev.ID)
	if err != nil {
		return nil, err
	}
	return ParseXinputProps(out), nil
}

func (b *xinputBackend) resolve(deviceQuery, propName string) (domain.PointerDevice, XinputProp, error) {
	devs, err := b.listAllDevices()
	if err != nil {
		return domain.PointerDevice{}, XinputProp{}, err
	}
	dev, err := MatchPointerDevice(devs, deviceQuery)
	if err != nil {
		return domain.PointerDevice{}, XinputProp{}, err
	}
	props, err := b.listDeviceProps(dev)
	if err != nil {
		return dev, XinputProp{}, err
	}
	prop, err := matchProp(props, propName)
	if err != nil {
		return dev, XinputProp{}, err
	}
	return dev, prop, nil
}

func libinputSpeedToPercent(raw string) (int, error) {
	val, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid pointer speed value %q from %s", raw, propAccelSpeed)
	}
	return domain.ClampPointerSpeed(int(math.Round((val + 1.0) * 50.0))), nil
}

func percentToLibinputSpeed(percent int) string {
	return fmt.Sprintf("%.2f", float64(percent)/50.0-1.0)
}

func (b *xinputBackend) GetPointerSpeed(device string) (domain.PointerSpeedState, error) {
	dev, err := b.resolveTargetDevice(device, false)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	props, err := b.listDeviceProps(dev)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	prop, err := matchProp(props, propAccelSpeed)
	if err != nil {
		return domain.PointerSpeedState{}, fmt.Errorf("pointer speed is not supported on %q (%s not found)", dev.Name, propAccelSpeed)
	}
	pct, err := libinputSpeedToPercent(prop.Value)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	return domain.PointerSpeedState{
		Backend: backendName,
		Device:  &dev,
		Percent: pct,
	}, nil
}

func (b *xinputBackend) SetPointerSpeed(device string, percent int) (domain.PointerSpeedState, error) {
	if percent < domain.MinPointerSpeedPercent || percent > domain.MaxPointerSpeedPercent {
		return domain.PointerSpeedState{}, fmt.Errorf("invalid pointer speed %d%%: must be between %d and %d", percent, domain.MinPointerSpeedPercent, domain.MaxPointerSpeedPercent)
	}
	dev, err := b.resolveTargetDevice(device, false)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	props, err := b.listDeviceProps(dev)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	prop, err := matchProp(props, propAccelSpeed)
	if err != nil {
		return domain.PointerSpeedState{}, fmt.Errorf("pointer speed is not supported on %q (%s not found)", dev.Name, propAccelSpeed)
	}
	val := percentToLibinputSpeed(percent)
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, val); err != nil {
		return domain.PointerSpeedState{}, err
	}
	return domain.PointerSpeedState{
		Backend: backendName,
		Device:  &dev,
		Percent: percent,
	}, nil
}

func (b *xinputBackend) AdjustPointerSpeed(device string, delta int) (domain.PointerSpeedState, error) {
	cur, err := b.GetPointerSpeed(device)
	if err != nil {
		return domain.PointerSpeedState{}, err
	}
	next := domain.ClampPointerSpeed(cur.Percent + delta)
	return b.SetPointerSpeed(cur.Device.ID, next)
}

func settingSpec(setting domain.PointerSetting) (propName string, preferTouchpad bool, err error) {
	switch setting {
	case domain.PointerSettingTouchpad:
		return propDeviceEnabled, true, nil
	case domain.PointerSettingTap:
		return propTappingEnabled, true, nil
	case domain.PointerSettingNaturalScroll:
		return propNaturalScroll, false, nil
	case domain.PointerSettingLeftHanded:
		return propLeftHanded, false, nil
	case domain.PointerSettingAccel:
		return propAccelProfile, false, nil
	default:
		return "", false, fmt.Errorf("unsupported pointer setting %q", setting)
	}
}

func parseAccelProfileTuple(raw string) ([]string, bool, error) {
	parts := strings.Split(raw, ",")
	if len(parts) < 2 {
		return nil, false, fmt.Errorf("unexpected %s value %q (expected at least 2 fields)", propAccelProfile, raw)
	}
	fields := make([]string, len(parts))
	for i, p := range parts {
		fields[i] = strings.TrimSpace(p)
	}
	return fields, fields[0] == "1", nil
}

func accelProfileArgs(tupleLen int, enabled bool) []string {
	if tupleLen < 2 {
		tupleLen = 2
	}
	args := make([]string, tupleLen)
	for i := range args {
		args[i] = "0"
	}
	if enabled {
		args[0] = "1"
	} else {
		args[1] = "1"
	}
	return args
}

func (b *xinputBackend) GetPointerBool(device string, setting domain.PointerSetting) (domain.PointerBoolState, error) {
	propName, preferTouchpad, err := settingSpec(setting)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	dev, err := b.resolveTargetDevice(device, preferTouchpad)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	props, err := b.listDeviceProps(dev)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	prop, err := matchProp(props, propName)
	if err != nil {
		return domain.PointerBoolState{}, fmt.Errorf("%s is not supported on %q (%s not found)", setting, dev.Name, propName)
	}
	var enabled bool
	if setting == domain.PointerSettingAccel {
		_, enabled, err = parseAccelProfileTuple(prop.Value)
		if err != nil {
			return domain.PointerBoolState{}, err
		}
	} else {
		enabled = strings.TrimSpace(prop.Value) == "1"
	}
	return domain.PointerBoolState{
		Backend: backendName,
		Device:  &dev,
		Setting: setting,
		Enabled: enabled,
	}, nil
}

func (b *xinputBackend) SetPointerBool(device string, setting domain.PointerSetting, mode domain.SwitchMode) (domain.PointerBoolState, error) {
	propName, preferTouchpad, err := settingSpec(setting)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	dev, err := b.resolveTargetDevice(device, preferTouchpad)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	props, err := b.listDeviceProps(dev)
	if err != nil {
		return domain.PointerBoolState{}, err
	}
	prop, err := matchProp(props, propName)
	if err != nil {
		return domain.PointerBoolState{}, fmt.Errorf("%s is not supported on %q (%s not found)", setting, dev.Name, propName)
	}

	if setting == domain.PointerSettingAccel {
		fields, curEnabled, parseErr := parseAccelProfileTuple(prop.Value)
		if parseErr != nil {
			return domain.PointerBoolState{}, parseErr
		}
		var next bool
		switch mode {
		case domain.SwitchOn:
			next = true
		case domain.SwitchOff:
			next = false
		case domain.SwitchToggle:
			next = !curEnabled
		default:
			return domain.PointerBoolState{}, fmt.Errorf("invalid %s mode %q", setting, mode)
		}
		args := append([]string{"set-prop", dev.ID, prop.Name}, accelProfileArgs(len(fields), next)...)
		if _, err := b.r.Run(backendName, args...); err != nil {
			return domain.PointerBoolState{}, err
		}
		return domain.PointerBoolState{
			Backend: backendName,
			Device:  &dev,
			Setting: setting,
			Enabled: next,
		}, nil
	}

	curEnabled := strings.TrimSpace(prop.Value) == "1"
	var next bool
	switch mode {
	case domain.SwitchOn:
		next = true
	case domain.SwitchOff:
		next = false
	case domain.SwitchToggle:
		next = !curEnabled
	default:
		return domain.PointerBoolState{}, fmt.Errorf("invalid %s mode %q", setting, mode)
	}
	val := "0"
	if next {
		val = "1"
	}
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, val); err != nil {
		return domain.PointerBoolState{}, err
	}
	return domain.PointerBoolState{
		Backend: backendName,
		Device:  &dev,
		Setting: setting,
		Enabled: next,
	}, nil
}

func (b *xinputBackend) ListOptions(deviceQuery string) (domain.PointerDevice, []domain.PointerOption, error) {
	devs, err := b.listAllDevices()
	if err != nil {
		return domain.PointerDevice{}, nil, err
	}
	dev, err := MatchPointerDevice(devs, deviceQuery)
	if err != nil {
		return domain.PointerDevice{}, nil, err
	}
	parsed, err := b.listDeviceProps(dev)
	if err != nil {
		return dev, nil, err
	}
	props := make([]domain.PointerOption, 0, len(parsed))
	for _, p := range parsed {
		props = append(props, domain.PointerOption{
			ID:    p.ID,
			Name:  p.Name,
			Value: p.Value,
		})
	}
	return dev, props, nil
}

func (b *xinputBackend) GetOption(deviceQuery, propName string) (domain.PointerDevice, domain.PointerOption, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, domain.PointerOption{}, err
	}
	return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name, Value: prop.Value}, nil
}

func (b *xinputBackend) SetOption(deviceQuery, propName, value string) (domain.PointerDevice, domain.PointerOption, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return domain.PointerDevice{}, domain.PointerOption{}, fmt.Errorf("option value must not be empty")
	}
	if strings.EqualFold(trimmed, "toggle") {
		return domain.PointerDevice{}, domain.PointerOption{}, fmt.Errorf("use toggle subcommand instead of passing \"toggle\" to set")
	}
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, domain.PointerOption{}, err
	}
	normVal := value
	curVal := strings.TrimSpace(prop.Value)
	if curVal == "0" || curVal == "1" {
		if mode, err := domain.ParseSwitchMode(value, "option"); err == nil {
			switch mode {
			case domain.SwitchOn:
				normVal = "1"
			case domain.SwitchOff:
				normVal = "0"
			}
		}
	}
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, normVal); err != nil {
		return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name}, err
	}
	return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name, Value: normVal}, nil
}

func (b *xinputBackend) ToggleOption(deviceQuery, propName string) (domain.PointerDevice, domain.PointerOption, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, domain.PointerOption{}, err
	}
	next := "0"
	if strings.TrimSpace(prop.Value) == "0" {
		next = "1"
	} else if strings.TrimSpace(prop.Value) != "1" {
		return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name, Value: prop.Value}, fmt.Errorf("option %q is not boolean (current value: %q)", prop.Name, prop.Value)
	}
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, next); err != nil {
		return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name}, err
	}
	return dev, domain.PointerOption{ID: prop.ID, Name: prop.Name, Value: next}, nil
}
