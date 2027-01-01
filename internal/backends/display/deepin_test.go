package display_test

import (
	"errors"
	"slices"
	"testing"

	"conf/internal/backends/display"
	"conf/internal/domain"
	"conf/internal/tools/dde/ddetest"
)

func deepinTestMonitor(name string, x int) map[string]any {
	v := func(data any) map[string]any { return map[string]any{"type": "v", "data": data} }
	return map[string]any{
		"Name": v(name), "Manufacturer": v("ACME"), "Model": v("M1"),
		"Connected": v(true), "Enabled": v(true), "X": v(x), "Y": v(0), "Rotation": v(1),
		"CurrentMode": v([]any{70, 1920, 1080, 60.0}),
		"Modes":       v([]any{[]any{70, 1920, 1080, 60.0}, []any{71, 1280, 720, 60.0}}),
	}
}

func TestDeepin(t *testing.T) {
	t.Parallel()
	bus := &ddetest.Bus{Props: map[string]any{"Monitors": []string{"/m/1", "/m/2"}, "Primary": "DP-1", "DisplayMode": 2}}
	failSave := false
	bus.OnCall = func(path, method string, _ []string) (any, error) {
		if method == "GetAll" {
			if path == "/m/1" {
				return deepinTestMonitor("DP-1", 0), nil
			}
			return deepinTestMonitor("HDMI-1", 1920), nil
		}
		if method == "Save" && failSave {
			return nil, errors.New("denied")
		}
		return nil, nil
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "DDE", "DISPLAY": ":0", "XDG_CONFIG_HOME": t.TempDir()}
	f := display.DeepinFactoryWithEnv(bus, func(k string) string { return env[k] })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	d, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := d.ListOutputs()
	if err != nil || len(outputs) != 2 || !outputs[0].Primary || outputs[1].Position != "+1920+0" {
		t.Fatalf("ListOutputs = %+v, %v", outputs, err)
	}
	arranger, ok := d.(domain.DisplayArranger)
	if !ok {
		t.Fatal("not an arranger")
	}
	screens, err := arranger.GetLayout(true)
	if err != nil {
		t.Fatal(err)
	}
	screens[1].X, screens[1].Width, screens[1].Height, screens[1].Rotate = 0, 1280, 720, "left"
	screens[0].X = 720
	screens[1].Primary, screens[0].Primary = true, false
	bus.Calls = nil
	if err := arranger.ApplyLayout(screens, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SetMode u 71", "SetPosition nn 720 0", "SetRotation q 2", "ApplyChanges", "Save", "SetPrimary s HDMI-1"} {
		if !slices.Contains(bus.Calls, want) {
			t.Errorf("missing %q in %q", want, bus.Calls)
		}
	}
	failSave = true
	bus.Calls = nil
	if err := arranger.ApplyLayout(screens, true); err == nil || !slices.Contains(bus.Calls, "ResetChanges") {
		t.Errorf("failed save = %v, %q", err, bus.Calls)
	}
	bus.Props["DisplayMode"] = 1
	if err := arranger.ApplyLayout(screens, true); err == nil {
		t.Error("applied a layout in mirror mode")
	}
	env["WAYLAND_DISPLAY"] = "wayland-0"
	if res := f.Probe(); res.OK {
		t.Error("Probe passed on Wayland")
	}
}
