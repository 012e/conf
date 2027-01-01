package display

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"conf/internal/dbusmock"
	"conf/internal/dbusx"
	"conf/internal/domain"

	"github.com/godbus/dbus/v5"
)

// fakeMutter serves org.gnome.Mutter.DisplayConfig on a private bus.
type fakeMutter struct {
	mu      sync.Mutex
	state   mutterState
	applied []mutterLogicalConfig
	method  uint32
	props   map[string]dbus.Variant
	reject  string
}

func (f *fakeMutter) GetCurrentState() (uint32, []mutterMonitor, []mutterLogical, map[string]dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state.Serial, f.state.Monitors, f.state.Logical, f.state.Props, nil
}

func (f *fakeMutter) ApplyMonitorsConfig(_, method uint32, logical []mutterLogicalConfig, props map[string]dbus.Variant) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.method, f.applied, f.props = method, logical, props
	if f.reject != "" {
		return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{f.reject})
	}
	return nil
}

func mutterTestMonitor(connector, serial string) mutterMonitor {
	current := map[string]dbus.Variant{"is-current": dbus.MakeVariant(true), "is-preferred": dbus.MakeVariant(true)}
	return mutterMonitor{
		Spec: mutterSpec{connector, "DEL", "U2720Q", serial},
		Modes: []mutterMode{
			{"1920x1080@60.000", 1920, 1080, 60, 1.25, []float64{1, 1.25, 1.5}, current},
			{"1280x720@60.000", 1280, 720, 60, 1, []float64{1}, map[string]dbus.Variant{}},
		},
		Props: map[string]dbus.Variant{"color-mode": dbus.MakeVariant(uint32(1))},
	}
}

// newMutterBackend has DP-1 and DP-2 mirrored at the left, DP-3 rotated next to them and DP-4 off.
func newMutterBackend(t *testing.T, layoutMode uint32) (*fakeMutter, *layoutBackend) {
	t.Helper()
	off := mutterTestMonitor("DP-4", "4")
	delete(off.Modes[0].Props, "is-current")
	f := &fakeMutter{state: mutterState{
		Serial:   7,
		Monitors: []mutterMonitor{mutterTestMonitor("DP-1", "1"), mutterTestMonitor("DP-2", "2"), mutterTestMonitor("DP-3", "3"), off},
		Logical: []mutterLogical{
			{0, 0, 1.5, 0, true, []mutterSpec{{Connector: "DP-1"}, {Connector: "DP-2"}}, map[string]dbus.Variant{}},
			{1280, 0, 1, 1, false, []mutterSpec{{Connector: "DP-3"}}, map[string]dbus.Variant{}},
		},
		Props: map[string]dbus.Variant{
			"layout-mode":                   dbus.MakeVariant(layoutMode),
			"supports-changing-layout-mode": dbus.MakeVariant(true),
		},
	}}
	addr := dbusmock.StartPrivateBus(t)
	conn := dbusmock.DialAndOwn(t, addr, mutterBusName)
	if err := conn.Export(f, mutterPath, mutterBusName); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME", "AUTORANDR_PROFILE_FOLDER": t.TempDir()}
	factory := MutterFactoryWithEnv(func(k string) string { return env[k] }, dbusx.DialAddress(addr))
	if res := factory.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	d, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	b := d.(*layoutBackend)
	b.lidClosed = func(string) bool { return false }
	return f, b
}

func TestMutterLogicalLayout(t *testing.T) {
	t.Parallel()
	f, b := newMutterBackend(t, mutterLayoutLogical)
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.DisplayScreen{
		{Name: "DP-1", Enabled: true, Primary: true, Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "normal", Scale: 1.5},
		{Name: "DP-2", Enabled: true, Primary: true, Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "normal", Scale: 1.5},
		{Name: "DP-3", Enabled: true, X: 1280, Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "left", Scale: 1},
		{Name: "DP-4", Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "normal", Scale: 1.25},
	}
	if !slices.Equal(screens, want) {
		t.Fatalf("GetLayout =\n%+v\nwant\n%+v", screens, want)
	}

	screens[3].Enabled, screens[3].X = true, 2360
	screens[2].Primary = true
	screens[0].Primary, screens[1].Primary = false, false
	if err := b.ApplyLayout(screens, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.method != mutterMethodTemporary || len(f.applied) != 3 || f.props["layout-mode"].Value() != mutterLayoutLogical {
		t.Fatalf("method %d, props %v, applied %+v", f.method, f.props, f.applied)
	}
	mirror, rotated, added := f.applied[0], f.applied[1], f.applied[2]
	if len(mirror.Monitors) != 2 || mirror.Primary || mirror.Scale != 1.5 || mirror.Monitors[0].Props["color-mode"].Value() != uint32(1) {
		t.Fatalf("mirror = %+v", mirror)
	}
	if !rotated.Primary || rotated.Transform != 1 || rotated.X != 1280 {
		t.Fatalf("rotated = %+v", rotated)
	}
	if added.Scale != 1.25 || added.Monitors[0].Mode != "1920x1080@60.000" {
		t.Fatalf("added = %+v", added)
	}
}

func TestMutterPhysicalLayoutKeepsScale(t *testing.T) {
	t.Parallel()
	f, b := newMutterBackend(t, 2)
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(screens, func(s domain.DisplayScreen) bool { return s.Scale != 0 }) {
		t.Fatalf("physical layout reports a scale: %+v", screens)
	}
	screens[2].Rotate = "inverted"
	if err := b.ApplyLayout(screens, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.applied[0].Scale != 1.5 || f.applied[1].Transform != 2 {
		t.Fatalf("applied = %+v", f.applied)
	}
}

func TestMutterApplyError(t *testing.T) {
	t.Parallel()
	f, b := newMutterBackend(t, mutterLayoutLogical)
	f.mu.Lock()
	f.reject = "Logical monitors not adjacent"
	f.mu.Unlock()
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	screens[2].X = 9000
	if err := b.ApplyLayout(screens, false); err == nil || !strings.Contains(err.Error(), "not adjacent") {
		t.Fatalf("ApplyLayout = %v", err)
	}
}

func TestMutterProbeUnreachable(t *testing.T) {
	t.Parallel()
	addr := dbusmock.StartPrivateBus(t)
	gnome := func(string) string { return "GNOME" }
	if res := MutterFactoryWithEnv(gnome, dbusx.DialAddress(addr)).Probe(); res.OK || res.Kind != "unreachable" {
		t.Fatalf("Probe = %+v", res)
	}
}
