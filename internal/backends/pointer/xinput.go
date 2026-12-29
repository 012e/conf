package pointer

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "xinput"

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
	_ domain.Pointer               = (*xinputBackend)(nil)
	_ domain.PointerPropertyLister = (*xinputBackend)(nil)
)

// ParseXinputList parses `xinput list` output into InputDevice entries with stable names.
func ParseXinputList(out string) []domain.InputDevice {
	var devices []domain.InputDevice
	for _, raw := range strings.Split(out, "\n") {
		clean := strings.TrimLeft(raw, "⎡⎜⎣↳∼~ \t")
		clean = strings.TrimSpace(clean)
		m := reXinputDev.FindStringSubmatch(clean)
		if m == nil {
			continue
		}
		role, kind := m[3], m[4]
		if role == "" {
			role = "slave"
			kind = "floating"
		}
		devices = append(devices, domain.InputDevice{
			Name: strings.TrimSpace(m[1]),
			ID:   m[2],
			Role: role,
			Kind: kind,
		})
	}
	return devices
}

type xinputProp struct {
	Name  string
	ID    string
	Value string
}

// ParseXinputProps parses `xinput list-props <id>` output.
func ParseXinputProps(out string) []xinputProp {
	var props []xinputProp
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		m := reXinputProp.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		props = append(props, xinputProp{
			Name:  strings.TrimSpace(m[1]),
			ID:    m[2],
			Value: strings.TrimSpace(m[3]),
		})
	}
	return props
}

func (b *xinputBackend) ListDevices() ([]domain.InputDevice, error) {
	out, err := b.r.Run(backendName, "list")
	if err != nil {
		return nil, err
	}
	return ParseXinputList(out), nil
}

// MatchInputDevice resolves a device by exact ID, exact Name, or case-insensitive substring (preferring slave devices).
func MatchInputDevice(devices []domain.InputDevice, query string) (domain.InputDevice, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return domain.InputDevice{}, fmt.Errorf("empty device query")
	}
	for _, d := range devices {
		if d.ID == q || d.Name == q {
			return d, nil
		}
	}
	ql := strings.ToLower(q)
	var matches []domain.InputDevice
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), ql) {
			matches = append(matches, d)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		// Prefer non-virtual slave devices if multiple match.
		var slaves []domain.InputDevice
		for _, m := range matches {
			if m.Role == "slave" && !strings.Contains(strings.ToLower(m.Name), "xtest") {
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
		return domain.InputDevice{}, fmt.Errorf("ambiguous input device %q; matches: %s", q, strings.Join(names, ", "))
	}
	return domain.InputDevice{}, fmt.Errorf("input device %q not found", q)
}

func matchProp(props []xinputProp, name string) (xinputProp, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, p := range props {
		if strings.ToLower(p.Name) == n {
			return p, nil
		}
	}
	var matches []xinputProp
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
		return xinputProp{}, fmt.Errorf("ambiguous property %q; matches: %s", name, strings.Join(names, ", "))
	}
	return xinputProp{}, fmt.Errorf("property %q not found", name)
}

func (b *xinputBackend) resolve(deviceQuery, propName string) (domain.InputDevice, xinputProp, error) {
	devs, err := b.ListDevices()
	if err != nil {
		return domain.InputDevice{}, xinputProp{}, err
	}
	dev, err := MatchInputDevice(devs, deviceQuery)
	if err != nil {
		return domain.InputDevice{}, xinputProp{}, err
	}
	out, err := b.r.Run(backendName, "list-props", dev.ID)
	if err != nil {
		return dev, xinputProp{}, err
	}
	prop, err := matchProp(ParseXinputProps(out), propName)
	if err != nil {
		return dev, xinputProp{}, err
	}
	return dev, prop, nil
}

func (b *xinputBackend) ListProperties(deviceQuery string) (domain.InputDevice, []domain.PointerProperty, error) {
	devs, err := b.ListDevices()
	if err != nil {
		return domain.InputDevice{}, nil, err
	}
	dev, err := MatchInputDevice(devs, deviceQuery)
	if err != nil {
		return domain.InputDevice{}, nil, err
	}
	out, err := b.r.Run(backendName, "list-props", dev.ID)
	if err != nil {
		return dev, nil, err
	}
	parsed := ParseXinputProps(out)
	props := make([]domain.PointerProperty, 0, len(parsed))
	for _, p := range parsed {
		props = append(props, domain.PointerProperty{
			ID:    p.ID,
			Name:  p.Name,
			Value: p.Value,
		})
	}
	return dev, props, nil
}

func (b *xinputBackend) GetProperty(deviceQuery, propName string) (domain.InputDevice, string, string, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, "", "", err
	}
	return dev, prop.Name, prop.Value, nil
}

func (b *xinputBackend) SetProperty(deviceQuery, propName, value string) (domain.InputDevice, string, string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return domain.InputDevice{}, "", "", fmt.Errorf("property value must not be empty")
	}
	if strings.EqualFold(trimmed, "toggle") {
		return domain.InputDevice{}, "", "", fmt.Errorf("use toggle subcommand instead of passing \"toggle\" to set")
	}
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, "", "", err
	}
	normVal := value
	curVal := strings.TrimSpace(prop.Value)
	if curVal == "0" || curVal == "1" {
		if mode, err := domain.ParseSwitchMode(value, "property"); err == nil {
			switch mode {
			case domain.SwitchOn:
				normVal = "1"
			case domain.SwitchOff:
				normVal = "0"
			}
		}
	}
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, normVal); err != nil {
		return dev, prop.Name, "", err
	}
	return dev, prop.Name, normVal, nil
}

func (b *xinputBackend) ToggleProperty(deviceQuery, propName string) (domain.InputDevice, string, string, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, "", "", err
	}
	next := "0"
	if strings.TrimSpace(prop.Value) == "0" {
		next = "1"
	} else if strings.TrimSpace(prop.Value) != "1" {
		return dev, prop.Name, prop.Value, fmt.Errorf("property %q is not boolean (current value: %q)", prop.Name, prop.Value)
	}
	if _, err := b.r.Run(backendName, "set-prop", dev.ID, prop.Name, next); err != nil {
		return dev, prop.Name, "", err
	}
	return dev, prop.Name, next, nil
}
