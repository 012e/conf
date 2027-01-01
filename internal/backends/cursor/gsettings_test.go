package cursor

import (
	"errors"
	"testing"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

func TestDesktopGsettingsCursors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop, schema string
		factory               func(execx.Runner, func(string) string, func() (string, error)) registry.Factory[domain.Cursor]
	}{
		{"cinnamon", "X-Cinnamon", "org.cinnamon.desktop.interface", CinnamonFactoryWithEnv},
		{"mate", "MATE", "org.mate.peripherals-mouse", MateFactoryWithEnv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			values := map[string]string{"cursor-theme": "", "cursor-size": "24"}
			var fail error
			runner := &fakeRunner{bins: map[string]bool{"gsettings": true}, handler: func(_ string, args ...string) (string, error) {
				switch {
				case args[0] == "list-schemas":
					return tc.schema + "\n", nil
				case args[1] != tc.schema:
					return "", errors.New("wrong schema " + args[1])
				case args[0] == "set":
					values[args[2]] = args[3]
					return "", fail
				}
				return values[args[2]] + "\n", nil
			}}
			env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop}[k] }
			f := tc.factory(runner, env, nil)
			if res := f.Probe(); !res.OK || f.Name != tc.name {
				t.Fatalf("%s: probe = %+v", f.Name, res)
			}
			if res := tc.factory(runner, func(string) string { return "GNOME" }, nil).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on GNOME = %+v", res)
			}
			b, err := f.New()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.SetCursor(domain.CursorSetOptions{Size: 32}); err == nil {
				t.Fatal("set a size without any theme")
			}
			st, err := b.SetCursor(domain.CursorSetOptions{Theme: "DMZ", Size: 32})
			if err != nil || st.Backend != tc.name || st.Theme != "DMZ" || st.Size != 32 {
				t.Fatalf("SetCursor = %+v, %v", st, err)
			}
			st, err = b.GetCursor()
			if err != nil || st.Theme != "DMZ" || st.Size != 32 || st.Targets[0].Path != tc.schema {
				t.Fatalf("GetCursor = %+v, %v", st, err)
			}
			fail = errors.New("boom")
			if _, err := b.SetCursor(domain.CursorSetOptions{Theme: "DMZ"}); err == nil {
				t.Fatal("reported success for a failed write")
			}
		})
	}
}
