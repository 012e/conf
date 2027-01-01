package session_test

import (
	"testing"

	"conf/internal/backends/session"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepin(t *testing.T) {
	t.Parallel()
	bus := &ddetest.Bus{Props: map[string]any{"LinePowerLockDelay": 600, "BatteryLockDelay": 300, "OnBattery": true}}
	f := session.DeepinFactory(bus, func(string) string { return "Deepin" })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.Status(); err != nil || !st.ScreenSaver || st.ScreenSaverSec != 300 {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	if st, err := b.SetScreenSaver("toggle"); err != nil || st.ScreenSaver {
		t.Fatalf("toggle off = %+v, %v", st, err)
	}
	if st, err := b.SetScreenSaver("on"); err != nil || st.ScreenSaverSec != 300 || bus.Props["LinePowerLockDelay"] != 900 {
		t.Fatalf("on = %+v, %v", st, err)
	}
	if st, err := b.SetScreenSaverTimeout(120); err != nil || st.ScreenSaverSec != 120 {
		t.Fatalf("timeout = %+v, %v", st, err)
	}
	if _, err := b.SetScreenSaverTimeout(-1); err == nil {
		t.Error("accepted a negative timeout")
	}
	if _, err := b.SetScreenSaver("blink"); err == nil {
		t.Error("accepted a bad mode")
	}
}
