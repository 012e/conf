package display

import (
	"strings"
	"testing"

	"conf/internal/dbusmock"
	"conf/internal/dbusx"
	"conf/internal/registry"

	"github.com/godbus/dbus/v5"
)

func TestMutterFamilySessions(t *testing.T) {
	t.Parallel()
	noBus := dbusx.DialAddress("unix:path=/nonexistent")
	for _, tc := range []struct {
		desktop, wayland string
		mutter, muffin   registry.FailKind
	}{
		{"X-Cinnamon", "wayland-0", registry.KindNotApplicable, registry.KindUnreachable},
		{"X-Cinnamon", "", registry.KindNotApplicable, registry.KindNotApplicable},
		{"Pantheon", "wayland-0", registry.KindUnreachable, registry.KindNotApplicable},
		{"Pantheon", "", registry.KindNotApplicable, registry.KindNotApplicable},
		{"Budgie:GNOME", "wayland-0", registry.KindNotApplicable, registry.KindNotApplicable},
		{"Budgie:GNOME", "", registry.KindUnreachable, registry.KindNotApplicable},
		{"MATE", "wayland-0", registry.KindNotApplicable, registry.KindNotApplicable},
	} {
		env := func(k string) string {
			return map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop, "WAYLAND_DISPLAY": tc.wayland}[k]
		}
		if res := MutterFactoryWithEnv(env, noBus).Probe(); res.Kind != tc.mutter {
			t.Errorf("mutter on %s %q = %+v", tc.desktop, tc.wayland, res)
		}
		if res := MuffinFactoryWithEnv(env, noBus).Probe(); res.Kind != tc.muffin {
			t.Errorf("muffin on %s %q = %+v", tc.desktop, tc.wayland, res)
		}
	}
}

func TestMuffinUsesItsOwnBusName(t *testing.T) {
	t.Parallel()
	f := &fakeMutter{state: mutterState{
		Serial:   3,
		Monitors: []mutterMonitor{mutterTestMonitor("DP-1", "1")},
		Logical:  []mutterLogical{{0, 0, 1, 0, true, []mutterSpec{{Connector: "DP-1"}}, map[string]dbus.Variant{}}},
		Props:    map[string]dbus.Variant{},
	}}
	addr := dbusmock.StartPrivateBus(t)
	conn := dbusmock.DialAndOwn(t, addr, muffinBusName)
	if err := conn.Export(f, muffinPath, muffinBusName); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "X-Cinnamon", "WAYLAND_DISPLAY": "wayland-0", "AUTORANDR_PROFILE_FOLDER": t.TempDir()}
	factory := MuffinFactoryWithEnv(func(k string) string { return env[k] }, dbusx.DialAddress(addr))
	if res := factory.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	d, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	b := d.(*layoutBackend)
	b.lidClosed = func(string) bool { return false }
	layout, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	layout[0].Rotate = "left"
	if err := b.ApplyLayout(layout, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if f.method != mutterMethodTemporary || len(f.applied) != 1 || f.applied[0].Transform != 1 {
		t.Fatalf("method %d, applied %+v", f.method, f.applied)
	}
	f.reject = "bad layout"
	f.mu.Unlock()
	if err := b.ApplyLayout(layout, false); err == nil || !strings.Contains(err.Error(), "Muffin rejected") {
		t.Fatalf("rejected layout: %v", err)
	}
}
