package display

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/dde"
)

const (
	deepinBackendName = "deepin"
	// deepinExtendMode is Display1's DisplayMode in which monitors have their own positions.
	deepinExtendMode = 2
)

// deepinRotations maps the RandR rotation bits Display1 uses.
var deepinRotations = map[int]string{1: xrandrNormal, 2: rotateLeft, 4: rotateInverted, 8: rotateRight}

// DeepinFactory returns the display factory for Deepin on X11.
func DeepinFactory(r execx.Runner) registry.Factory[domain.Display] {
	return DeepinFactoryWithEnv(r, os.Getenv)
}

// DeepinFactoryWithEnv is DeepinFactory with a custom environment lookup.
func DeepinFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Display]{
		Name:     deepinBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if desktop.Is(getenv, "DDE", "Deepin") && desktop.IsWayland(getenv) {
				return registry.NotApplicable("the Deepin display backend is for X11 sessions")
			}
			return dde.Probe(r, getenv, dde.Display)
		},
		New: func() (domain.Display, error) {
			service, err := dde.Find(r, dde.Display)
			if err != nil {
				return nil, err
			}
			return newLayoutBackend(deepinBackendName, deepinDriver{r: r, service: service}, getenv), nil
		},
	}
}

type deepinDriver struct {
	r       execx.Runner
	service dde.Endpoint
}

type deepinMonitor struct {
	Name, Manufacturer, Model string
	Connected, Enabled        bool
	X, Y, Rotation            int
	// A mode is [id, width, height, refresh].
	CurrentMode []float64
	Modes       [][]float64
}

func (d deepinDriver) object(path, iface string) busctl.Object {
	return busctl.User(d.r, d.service.Name, path, iface)
}

// monitor reads all properties of one monitor object in a single call.
func (d deepinDriver) monitor(path string) (deepinMonitor, error) {
	var (
		m     deepinMonitor
		props map[string]struct {
			Data json.RawMessage `json:"data"`
		}
	)
	if err := d.object(path, "org.freedesktop.DBus.Properties").Query(&props, "GetAll", "s", d.service.Name+".Monitor"); err != nil {
		return m, err
	}
	values := make(map[string]json.RawMessage, len(props))
	for name, v := range props {
		values[name] = v.Data
	}
	data, err := json.Marshal(values)
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err != nil {
		return m, fmt.Errorf("decode Deepin monitor %s: %w", path, err)
	}
	return m, nil
}

func deepinMode(v []float64) (videoMode, error) {
	if len(v) != 4 {
		return videoMode{}, fmt.Errorf("unexpected Deepin display mode %v", v)
	}
	return videoMode{id: strconv.Itoa(int(v[0])), width: int(v[1]), height: int(v[2]), refresh: v[3]}, nil
}

func (d deepinDriver) query() (displayState, error) {
	var (
		paths   []string
		primary string
		mode    int
	)
	if err := d.service.Get(&paths, "Monitors"); err != nil {
		return displayState{}, err
	}
	if err := d.service.Get(&primary, "Primary"); err != nil {
		return displayState{}, err
	}
	if err := d.service.Get(&mode, "DisplayMode"); err != nil {
		return displayState{}, err
	}

	st := displayState{hasPrimary: true}
	objects := map[string]string{}
	for _, path := range paths {
		m, err := d.monitor(path)
		if err != nil {
			return displayState{}, err
		}
		if !m.Connected {
			st.disconnected = append(st.disconnected, m.Name)
			continue
		}
		objects[m.Name] = path
		rotate, ok := deepinRotations[m.Rotation&0xf]
		if !ok {
			rotate = xrandrNormal
		}
		mon := monitor{
			id:     monitorID{Make: m.Manufacturer, Model: m.Model},
			screen: domain.DisplayScreen{Name: m.Name, Enabled: m.Enabled, Primary: m.Name == primary, Rotate: rotate},
		}
		current, err := deepinMode(m.CurrentMode)
		if err != nil {
			return displayState{}, err
		}
		for _, v := range m.Modes {
			vm, err := deepinMode(v)
			if err != nil {
				return displayState{}, err
			}
			vm.current = vm.id == current.id
			mon.modes = append(mon.modes, vm)
		}
		if m.Enabled {
			mon.screen.X, mon.screen.Y = m.X, m.Y
		}
		if best, err := pickMode(mon.modes, 0, 0, ""); err == nil {
			mon.screen.Width, mon.screen.Height, mon.screen.Refresh = best.width, best.height, best.rate()
		}
		st.monitors = append(st.monitors, mon)
	}
	st.apply = func(targets []target) error {
		if len(targets) > 1 && mode != deepinExtendMode {
			return errors.New("deepin is not in extended display mode; choose Extend in Control Center first")
		}
		return d.apply(objects, primary, targets)
	}
	return st, nil
}

// apply stages every change, then applies and saves them together.
func (d deepinDriver) apply(objects map[string]string, primary string, targets []target) (err error) {
	for _, t := range targets {
		if t.Enabled && (t.X < math.MinInt16 || t.X > math.MaxInt16 || t.Y < math.MinInt16 || t.Y > math.MaxInt16) {
			return fmt.Errorf("invalid argument: position %d,%d of %s is out of range", t.X, t.Y, t.Name)
		}
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, d.service.Call("ResetChanges"))
		}
	}()
	newPrimary := ""
	for _, t := range targets {
		obj := d.object(objects[t.Name], d.service.Name+".Monitor")
		if err := obj.Call("Enable", "b", strconv.FormatBool(t.Enabled)); err != nil {
			return err
		}
		if !t.Enabled {
			continue
		}
		if t.Primary && t.Name != primary {
			newPrimary = t.Name
		}
		if t.mode.id != "" {
			if err := obj.Call("SetMode", "u", t.mode.id); err != nil {
				return err
			}
		}
		if err := obj.Call("SetPosition", "nn", strconv.Itoa(t.X), strconv.Itoa(t.Y)); err != nil {
			return err
		}
		for bit, name := range deepinRotations {
			if name == t.Rotate {
				if err := obj.Call("SetRotation", "q", strconv.Itoa(bit)); err != nil {
					return err
				}
			}
		}
	}
	if err := d.service.Call("ApplyChanges"); err != nil {
		return err
	}
	if err := d.service.Call("Save"); err != nil {
		return fmt.Errorf("layout applied but not saved: %w", err)
	}
	if newPrimary != "" {
		return d.service.Call("SetPrimary", "s", newPrimary)
	}
	return nil
}
