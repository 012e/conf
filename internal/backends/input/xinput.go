package input

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

var (
	reXinputDev  = regexp.MustCompile(`^(.*?)\s+id=(\d+)\s+\[(master|slave)\s+(pointer|keyboard)(?:\s+\(\d+\))?\]`)
	reXinputProp = regexp.MustCompile(`^(.+?)\s+\((\d+)\):\s*(.*)$`)
)

// XinputFactory returns the registry factory for X11 input control (xinput + setxkbmap).
func XinputFactory(r execx.Runner) registry.Factory[domain.Input] {
	return registry.Factory[domain.Input]{
		Name:     "xinput",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if os.Getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, "xinput"); !ok {
				return registry.Fail("xinput not found in PATH")
			}
			return registry.OK("X11 session with xinput")
		},
		New: func() (domain.Input, error) {
			return &xinputBackend{r: r}, nil
		},
	}
}

type xinputBackend struct {
	r execx.Runner
}

// ParseXinputList parses `xinput list` output into InputDevice entries with stable names.
func ParseXinputList(out string) []domain.InputDevice {
	var devices []domain.InputDevice
	for _, raw := range strings.Split(out, "\n") {
		clean := strings.TrimLeft(raw, "⎡⎜⎣↳ \t")
		clean = strings.TrimSpace(clean)
		m := reXinputDev.FindStringSubmatch(clean)
		if m == nil {
			continue
		}
		devices = append(devices, domain.InputDevice{
			Name: strings.TrimSpace(m[1]),
			ID:   m[2],
			Role: m[3],
			Kind: m[4],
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
	out, err := b.r.Run("xinput", "list")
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
	out, err := b.r.Run("xinput", "list-props", dev.ID)
	if err != nil {
		return dev, xinputProp{}, err
	}
	prop, err := matchProp(ParseXinputProps(out), propName)
	if err != nil {
		return dev, xinputProp{}, err
	}
	return dev, prop, nil
}

func (b *xinputBackend) GetProperty(deviceQuery, propName string) (domain.InputDevice, string, string, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, "", "", err
	}
	return dev, prop.Name, prop.Value, nil
}

func (b *xinputBackend) SetProperty(deviceQuery, propName, value string) (domain.InputDevice, string, string, error) {
	dev, prop, err := b.resolve(deviceQuery, propName)
	if err != nil {
		return dev, "", "", err
	}
	normVal := value
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "enable", "enabled", "true":
		normVal = "1"
	case "off", "disable", "disabled", "false":
		normVal = "0"
	}
	if _, err := b.r.Run("xinput", "set-prop", dev.ID, prop.Name, normVal); err != nil {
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
	if _, err := b.r.Run("xinput", "set-prop", dev.ID, prop.Name, next); err != nil {
		return dev, prop.Name, "", err
	}
	return dev, prop.Name, next, nil
}

// ParseSetxkbmap parses `setxkbmap -query` output.
func ParseSetxkbmap(out string) domain.KeyboardState {
	var st domain.KeyboardState
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "rules":
			st.Rules = v
		case "model":
			st.Model = v
		case "layout":
			st.Layout = v
		case "variant":
			st.Variant = v
		case "options":
			st.Options = v
		}
	}
	return st
}

func (b *xinputBackend) GetKeyboard() (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	out, err := b.r.Run("setxkbmap", "-query")
	if err != nil {
		return domain.KeyboardState{}, err
	}
	return ParseSetxkbmap(out), nil
}

func (b *xinputBackend) SetKeyboardLayout(layout, variant string) (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	args := []string{"-layout", layout}
	if variant != "" {
		args = append(args, "-variant", variant)
	}
	if _, err := b.r.Run("setxkbmap", args...); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}

func (b *xinputBackend) SetKeyboardOptions(options string) (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	if _, err := b.r.Run("setxkbmap", "-option", "", "-option", options); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}
