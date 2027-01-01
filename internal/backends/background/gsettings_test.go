package background

import (
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

func TestDesktopGsettingsBackgrounds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop, schema string
		factory               func(execx.Runner, func(string) string) registry.Factory[domain.Background]
		image, color          []string // expected writes
	}{
		{
			name: "cinnamon", desktop: "X-Cinnamon", schema: "org.cinnamon.desktop.background", factory: CinnamonFactoryWithEnv,
			image: []string{"picture-uri=file:///tmp/a%20b.png", "picture-options=scaled"},
			color: []string{"picture-options=none", "primary-color=#112233", "color-shading-type=solid"},
		},
		{
			name: "mate", desktop: "MATE", schema: "org.mate.background", factory: MateFactoryWithEnv,
			image: []string{"draw-background=true", "picture-filename=/tmp/a b.png", "picture-options=scaled"},
			color: []string{"picture-filename=", "primary-color=#112233", "color-shading-type=solid"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			values := map[string]string{"picture-options": "zoom", "primary-color": "#000000"}
			var writes []string
			runner := &fakeRunner{bins: map[string]bool{"gsettings": true}, handler: func(_ string, args ...string) (string, error) {
				switch args[0] {
				case "list-schemas":
					return tc.schema + "\n", nil
				case "list-keys":
					return "picture-uri\n", nil
				case "set":
					values[args[2]] = args[3]
					writes = append(writes, args[2]+"="+args[3])
					return "", nil
				}
				return "'" + values[args[2]] + "'\n", nil
			}}
			env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop}[k] }
			f := tc.factory(runner, env)
			if res := f.Probe(); !res.OK || f.Name != tc.name {
				t.Fatalf("%s: probe = %+v", f.Name, res)
			}
			if res := tc.factory(runner, func(string) string { return "GNOME" }).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on GNOME = %+v", res)
			}
			b, err := f.New()
			if err != nil {
				t.Fatal(err)
			}
			check := func(want domain.BackgroundEntry) {
				t.Helper()
				st, err := b.GetBackground()
				if err != nil || st.Backend != tc.name || st.Source != tc.schema || !slices.Equal(st.Entries, []domain.BackgroundEntry{want}) {
					t.Fatalf("state = %+v, %v; want %+v", st, err, want)
				}
			}

			if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/a b.png", Mode: domain.BackgroundModeFit}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(writes, tc.image) {
				t.Fatalf("writes = %q, want %q", writes, tc.image)
			}
			check(domain.BackgroundEntry{Path: "/tmp/a b.png", Color: "#000000", Mode: domain.BackgroundModeFit})

			writes = nil
			if _, err := b.SetBackground(domain.BackgroundSetOptions{Color: "#112233"}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(writes, tc.color) {
				t.Fatalf("writes = %q, want %q", writes, tc.color)
			}
			check(domain.BackgroundEntry{Color: "#112233"})

			writes = nil
			_, err = b.SetBackground(domain.BackgroundSetOptions{Path: "/tmp/a.png", Output: "eDP-1"})
			if err == nil || !strings.Contains(err.Error(), tc.name) || len(writes) != 0 {
				t.Fatalf("per-output: %v, writes = %q", err, writes)
			}
		})
	}
}
