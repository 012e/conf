package colorscheme_test

import (
	"testing"
	"time"

	"conf/internal/backends/colorscheme"
	"conf/internal/domain"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepin(t *testing.T) {
	t.Parallel()
	bus := &ddetest.Bus{Props: map[string]any{"GlobalTheme": "bloom.light"}}
	bus.OnCall = func(_, method string, args []string) (any, error) {
		if method == "Set" && args[2] != "broken.dark" {
			bus.Props["GlobalTheme"] = args[2]
		}
		return nil, nil
	}
	f := colorscheme.DeepinFactoryWithEnv(bus, func(string) string { return "DDE" }, func(time.Duration) {})
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		pref  domain.ColorSchemePreference
		theme string
	}{{domain.ColorSchemeDark, "bloom.dark"}, {domain.ColorSchemeDefault, "bloom"}, {domain.ColorSchemeLight, "bloom.light"}} {
		st, err := b.SetColorScheme(tt.pref)
		if err != nil || st.Scheme != tt.pref || bus.Props["GlobalTheme"] != tt.theme {
			t.Errorf("Set %s = %+v, %v (%v)", tt.pref, st, err, bus.Props["GlobalTheme"])
		}
		if got, err := b.GetColorScheme(); err != nil || got.Scheme != tt.pref {
			t.Errorf("Get = %+v, %v", got, err)
		}
	}
	bus.Props["GlobalTheme"] = "broken.light"
	if _, err := b.SetColorScheme(domain.ColorSchemeDark); err == nil {
		t.Error("ignored a theme that did not change")
	}
	if _, err := b.SetColorScheme("blue"); err == nil {
		t.Error("accepted an unknown scheme")
	}
}
