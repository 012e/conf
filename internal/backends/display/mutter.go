package display

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"

	"conf/internal/dbusx"
	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"

	"github.com/godbus/dbus/v5"
)

const (
	mutterBackendName = "mutter"
	muffinBackendName = "muffin"

	mutterBusName = "org.gnome.Mutter.DisplayConfig"
	mutterPath    = dbus.ObjectPath("/org/gnome/Mutter/DisplayConfig")
	// Muffin, Cinnamon's fork of Mutter, serves the same interface under its own name.
	muffinBusName = "org.cinnamon.Muffin.DisplayConfig"
	muffinPath    = dbus.ObjectPath("/org/cinnamon/Muffin/DisplayConfig")

	// Temporary: the persistent method (2) makes GNOME Shell pop a confirm-or-revert
	// dialog, which reverts the change unless someone clicks it.
	mutterMethodTemporary uint32 = 1

	mutterLayoutLogical uint32 = 1
)

// The D-Bus types of org.gnome.Mutter.DisplayConfig.
type (
	mutterSpec struct {
		Connector, Vendor, Product, Serial string
	}
	mutterMode struct {
		ID             string
		Width, Height  int32
		Refresh        float64
		PreferredScale float64
		Scales         []float64
		Props          map[string]dbus.Variant
	}
	mutterMonitor struct {
		Spec  mutterSpec
		Modes []mutterMode
		Props map[string]dbus.Variant
	}
	mutterLogical struct {
		X, Y      int32
		Scale     float64
		Transform uint32
		Primary   bool
		Monitors  []mutterSpec
		Props     map[string]dbus.Variant
	}
	mutterState struct {
		Serial   uint32
		Monitors []mutterMonitor
		Logical  []mutterLogical
		Props    map[string]dbus.Variant
	}
	mutterMonitorConfig struct {
		Connector, Mode string
		Props           map[string]dbus.Variant
	}
	mutterLogicalConfig struct {
		X, Y      int32
		Scale     float64
		Transform uint32
		Primary   bool
		Monitors  []mutterMonitorConfig
	}
)

// MutterFactory returns the display factory for GNOME, on both X11 and Wayland, and
// for Pantheon on Wayland.
func MutterFactory() registry.Factory[domain.Display] {
	return MutterFactoryWithEnv(os.Getenv, nil)
}

// MutterFactoryWithEnv is MutterFactory with a custom environment lookup and session bus dialer.
func MutterFactoryWithEnv(getenv func(string) string, dial dbusx.DialFunc) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	driver := mutterDriver{dial: dial, bus: mutterBusName, path: mutterPath, label: "Mutter"}
	return mutterFactory(mutterBackendName, getenv, driver, func() registry.ProbeResult {
		// On X11, xrandr already serves Pantheon.
		// Budgie's Wayland session calls itself GNOME but runs labwc.
		labwc := desktop.Is(getenv, "budgie") && desktop.IsWayland(getenv)
		if desktop.Is(getenv, "gnome") && !labwc || desktop.Is(getenv, "pantheon") && desktop.IsWayland(getenv) {
			return registry.OK("")
		}
		return registry.OtherDesktop("not a GNOME session")
	})
}

// MuffinFactory returns the display factory for Cinnamon on Wayland.
func MuffinFactory() registry.Factory[domain.Display] {
	return MuffinFactoryWithEnv(os.Getenv, nil)
}

// MuffinFactoryWithEnv is MuffinFactory with a custom environment lookup and session bus dialer.
func MuffinFactoryWithEnv(getenv func(string) string, dial dbusx.DialFunc) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	driver := mutterDriver{dial: dial, bus: muffinBusName, path: muffinPath, label: "Muffin"}
	return mutterFactory(muffinBackendName, getenv, driver, func() registry.ProbeResult {
		if !desktop.Is(getenv, "x-cinnamon", "cinnamon") || !desktop.IsWayland(getenv) {
			return registry.OtherDesktop("not a Cinnamon Wayland session")
		}
		return registry.OK("")
	})
}

func mutterFactory(name string, getenv func(string) string, driver mutterDriver, session func() registry.ProbeResult) registry.Factory[domain.Display] {
	if driver.dial == nil {
		driver.dial = dbusx.ConnectSessionBus
	}
	return registry.Factory[domain.Display]{
		Name:     name,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := session(); !res.OK {
				return res
			}
			if _, err := driver.state(); err != nil {
				return registry.Unreachable(name, err.Error())
			}
			return registry.OK(driver.label + " DisplayConfig available")
		},
		New: func() (domain.Display, error) {
			return newLayoutBackend(name, driver, getenv), nil
		},
	}
}

type mutterDriver struct {
	dial  dbusx.DialFunc
	bus   string // also the interface name
	path  dbus.ObjectPath
	label string
}

func (d mutterDriver) call(method string, args []any, out ...any) error {
	conn, err := d.dial()
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), execx.DefaultTimeout)
	defer cancel()
	call := conn.Object(d.bus, d.path).CallWithContext(ctx, d.bus+"."+method, 0, args...)
	if call.Err != nil {
		return call.Err
	}
	return call.Store(out...)
}

func (d mutterDriver) state() (mutterState, error) {
	var s mutterState
	if err := d.call("GetCurrentState", nil, &s.Serial, &s.Monitors, &s.Logical, &s.Props); err != nil {
		return mutterState{}, fmt.Errorf("read %s display state: %w", d.label, err)
	}
	return s, nil
}

func mutterProp[T any](props map[string]dbus.Variant, key string) (T, bool) {
	v, ok := props[key].Value().(T)
	return v, ok
}

func toVideoModes(modes []mutterMode) []videoMode {
	out := make([]videoMode, len(modes))
	for i, m := range modes {
		current, _ := mutterProp[bool](m.Props, "is-current")
		preferred, _ := mutterProp[bool](m.Props, "is-preferred")
		rateMode, _ := mutterProp[string](m.Props, "refresh-rate-mode")
		out[i] = videoMode{
			id: m.ID, width: int(m.Width), height: int(m.Height), refresh: m.Refresh,
			current: current, preferred: preferred, variable: rateMode == "variable",
		}
	}
	return out
}

func (d mutterDriver) query() (displayState, error) {
	s, err := d.state()
	if err != nil {
		return displayState{}, err
	}
	// Mutter omits layout-mode when it is fixed to logical.
	layoutMode, ok := mutterProp[uint32](s.Props, "layout-mode")
	if !ok {
		layoutMode = mutterLayoutLogical
	}
	st := displayState{scaled: layoutMode == mutterLayoutLogical, hasPrimary: true}
	for _, m := range s.Monitors {
		if lease, _ := mutterProp[bool](m.Props, "is-for-lease"); lease {
			continue
		}
		mon := monitor{
			screen: domain.DisplayScreen{Name: m.Spec.Connector, Rotate: xrandrNormal},
			id:     monitorID{Make: m.Spec.Vendor, Model: m.Spec.Product, Serial: m.Spec.Serial},
			modes:  toVideoModes(m.Modes),
		}
		for _, l := range s.Logical {
			if !slices.ContainsFunc(l.Monitors, func(spec mutterSpec) bool { return spec.Connector == m.Spec.Connector }) {
				continue
			}
			mon.screen.Enabled = true
			mon.screen.X, mon.screen.Y = int(l.X), int(l.Y)
			mon.screen.Primary = l.Primary
			mon.screen.Rotate = wlRotations[l.Transform%4]
			if st.scaled {
				mon.screen.Scale = l.Scale
			}
		}
		if mode, err := pickMode(mon.modes, 0, 0, ""); err == nil {
			mon.screen.Width, mon.screen.Height, mon.screen.Refresh = mode.width, mode.height, mode.rate()
			if !mon.screen.Enabled && st.scaled {
				mon.screen.Scale = preferredScale(m, mode.id)
			}
		}
		st.monitors = append(st.monitors, mon)
	}
	st.apply = func(targets []target) error { return d.apply(s, layoutMode, targets) }
	return st, nil
}

func preferredScale(m mutterMonitor, modeID string) float64 {
	for _, mode := range m.Modes {
		if mode.ID == modeID {
			return mode.PreferredScale
		}
	}
	return 1
}

// supportedScale returns the mode's scale nearest to want. Mutter accepts only its exact values.
func supportedScale(mode mutterMode, want float64) float64 {
	if len(mode.Scales) == 0 {
		return want
	}
	return slices.MinFunc(mode.Scales, func(a, b float64) int {
		if math.Abs(a-want) < math.Abs(b-want) {
			return -1
		}
		return 1
	})
}

// logicalConfigs builds the ApplyMonitorsConfig layout. Screens sharing a position
// are mirrored, which Mutter models as one logical monitor.
func logicalConfigs(s mutterState, layoutMode uint32, targets []target) ([]mutterLogicalConfig, error) {
	var logical []mutterLogicalConfig
	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		if t.mode.id == "" {
			return nil, fmt.Errorf("output %s: Mutter reports no usable mode", t.Name)
		}
		i := slices.IndexFunc(s.Monitors, func(m mutterMonitor) bool { return m.Spec.Connector == t.Name })
		if i < 0 {
			return nil, fmt.Errorf("unknown output %q", t.Name)
		}
		m := s.Monitors[i]
		j := slices.IndexFunc(m.Modes, func(mode mutterMode) bool { return mode.ID == t.mode.id })

		// The current transform and scale stay unless the caller changed them,
		// which keeps flipped screens flipped.
		var transform uint32
		scale := t.Scale
		for _, l := range s.Logical {
			if slices.ContainsFunc(l.Monitors, func(spec mutterSpec) bool { return spec.Connector == t.Name }) {
				transform = l.Transform
				if layoutMode != mutterLayoutLogical {
					scale = l.Scale
				}
			}
		}
		if wlRotations[transform%4] != t.Rotate {
			transform = uint32(slices.Index(wlRotations[:], t.Rotate))
		}
		if scale <= 0 {
			// A screen being enabled in physical layout mode: follow the others.
			scale = m.Modes[j].PreferredScale
			if required, _ := mutterProp[bool](s.Props, "global-scale-required"); required && len(s.Logical) > 0 {
				scale = s.Logical[0].Scale
			}
		}
		scale = supportedScale(m.Modes[j], scale)

		props := map[string]dbus.Variant{}
		if v, ok := mutterProp[bool](m.Props, "is-underscanning"); ok {
			props["underscanning"] = dbus.MakeVariant(v)
		}
		for _, key := range []string{"color-mode", "rgb-range"} {
			if v, ok := m.Props[key]; ok {
				props[key] = v
			}
		}
		config := mutterMonitorConfig{Connector: t.Name, Mode: t.mode.id, Props: props}

		x, y := int32(t.X), int32(t.Y)
		k := slices.IndexFunc(logical, func(l mutterLogicalConfig) bool { return l.X == x && l.Y == y })
		if k < 0 {
			logical = append(logical, mutterLogicalConfig{
				X: x, Y: y, Scale: scale, Transform: transform, Primary: t.Primary,
				Monitors: []mutterMonitorConfig{config},
			})
			continue
		}
		l := &logical[k]
		if l.Scale != scale || l.Transform != transform {
			return nil, fmt.Errorf("mirrored outputs %s and %s need the same scale and rotation", l.Monitors[0].Connector, t.Name)
		}
		l.Primary = l.Primary || t.Primary
		l.Monitors = append(l.Monitors, config)
	}
	if len(logical) == 0 {
		return nil, errors.New("at least one screen must remain enabled")
	}
	// Mutter requires exactly one primary.
	primary := max(0, slices.IndexFunc(logical, func(l mutterLogicalConfig) bool { return l.Primary }))
	for i := range logical {
		logical[i].Primary = i == primary
	}
	return logical, nil
}

func (d mutterDriver) apply(s mutterState, layoutMode uint32, targets []target) error {
	logical, err := logicalConfigs(s, layoutMode, targets)
	if err != nil {
		return err
	}
	props := map[string]dbus.Variant{}
	if ok, _ := mutterProp[bool](s.Props, "supports-changing-layout-mode"); ok {
		props["layout-mode"] = dbus.MakeVariant(layoutMode)
	}
	var lease []mutterSpec
	for _, m := range s.Monitors {
		if v, _ := mutterProp[bool](m.Props, "is-for-lease"); v {
			lease = append(lease, m.Spec)
		}
	}
	if len(lease) > 0 {
		props["monitors-for-lease"] = dbus.MakeVariant(lease)
	}
	if err := d.call("ApplyMonitorsConfig", []any{s.Serial, mutterMethodTemporary, logical, props}); err != nil {
		return fmt.Errorf("%s rejected the layout: %w", d.label, err)
	}
	return nil
}
