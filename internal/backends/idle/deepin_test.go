package idle_test

import (
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepinIdle(t *testing.T) {
	t.Parallel()
	bus := &ddetest.Bus{Props: map[string]any{"LinePowerSleepDelay": 1800, "BatterySleepDelay": 900}}
	getenv := func(string) string { return "DDE" }
	f := idle.DeepinSleepFactory(bus, getenv)
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	sec := func(n int) *int { return &n }
	st, err := b.SetTimeouts(domain.IdleTimeoutUpdate{BatterySec: sec(0)})
	if err != nil || st.ACSec != 1800 || st.BatterySec != 0 {
		t.Fatalf("SetTimeouts = %+v, %v", st, err)
	}
	for _, u := range []domain.IdleTimeoutUpdate{{}, {ACSec: sec(-1)}, {ACSec: sec(1 << 40)}} {
		if _, err := b.SetTimeouts(u); err == nil {
			t.Errorf("SetTimeouts(%+v) succeeded", u)
		}
	}
	if len(bus.Calls) != 1 {
		t.Errorf("calls = %q", bus.Calls)
	}
	delete(bus.Props, "BatterySleepDelay")
	if _, err := b.Status(); err == nil {
		t.Error("Status ignored a missing property")
	}
	bus.Down = true
	if res := idle.DeepinScreenOffFactory(bus, getenv).Probe(); res.Kind != registry.KindUnreachable {
		t.Errorf("Probe with no service = %+v", res)
	}
}
