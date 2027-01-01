package colorscheme_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"conf/internal/backends/colorscheme"
	"conf/internal/domain"
	"conf/internal/registry"
)

const (
	dark  = domain.ColorSchemeDark
	light = domain.ColorSchemeLight
	def   = domain.ColorSchemeDefault

	darkBG  = "32,35,38"
	lightBG = "239,240,241"
)

// fakeDesktop emulates gsettings, the KDE tools and the settings portal.
// The portal mirrors the stored setting unless portalValue pins it.
type fakeDesktop struct {
	missing     map[string]bool
	value       string // gsettings color-scheme
	background  string // kdeglobals window background; empty is unset
	auto        bool
	noKey       bool
	ignoreSet   bool
	noPortal    bool
	oldPortal   bool
	portalValue *int
	portalLag   int // stale portal reads before it catches up
	applied     []string
	sleeps      int
}

func (f *fakeDesktop) LookPath(name string) (string, error) {
	if f.missing[name] {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (f *fakeDesktop) sleep(time.Duration) { f.sleeps++ }

func (f *fakeDesktop) portal() int {
	if f.portalValue != nil {
		return *f.portalValue
	}
	if f.portalLag > 0 {
		f.portalLag--
		return 0
	}
	switch {
	case f.value == "prefer-dark" || f.background == darkBG:
		return 1
	case f.value == "default":
		return 0
	}
	return 2
}

func (f *fakeDesktop) Run(name string, args ...string) (string, error) {
	switch name {
	case "gsettings":
		switch args[0] {
		case "list-schemas":
			return "org.gnome.desktop.interface\n", nil
		case "list-keys":
			if f.noKey {
				return "gtk-theme\n", nil
			}
			return "gtk-theme\ncolor-scheme\n", nil
		case "get":
			return "'" + f.value + "'\n", nil
		case "set":
			if !f.ignoreSet {
				f.value = args[3]
			}
			return "", nil
		}
	case "kreadconfig5", "kreadconfig6":
		switch key := args[slices.Index(args, "--key")+1]; {
		case key == "BackgroundNormal" && f.background != "":
			return f.background + "\n", nil
		case key == "AutomaticLookAndFeel" && f.auto:
			return "true\n", nil
		}
		return args[slices.Index(args, "--default")+1] + "\n", nil
	case "plasma-apply-colorscheme":
		f.applied = append(f.applied, args[0])
		if !f.ignoreSet {
			f.background = map[string]string{"BreezeDark": darkBG, "BreezeLight": lightBG}[args[0]]
		}
		return "", nil
	case "busctl":
		method := args[len(args)-4]
		switch {
		case f.noPortal:
			return "", errors.New("the name is not activatable")
		case method == "ReadOne" && f.oldPortal:
			return "", errors.New("unknown method")
		case method == "ReadOne":
			return fmt.Sprintf(`{"type":"v","data":[{"type":"u","data":%d}]}`, f.portal()), nil
		case method == "Read":
			return fmt.Sprintf(`{"type":"v","data":[{"type":"v","data":{"type":"u","data":%d}}]}`, f.portal()), nil
		}
	}
	return "", fmt.Errorf("unexpected command: %s %v", name, args)
}

func envOf(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

var (
	gnome = envOf("XDG_CURRENT_DESKTOP", "ubuntu:GNOME", "WAYLAND_DISPLAY", "wayland-0")
	kde   = envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "6", "DISPLAY", ":0")
)

func newBackend(t *testing.T, factory string, f *fakeDesktop) domain.ColorScheme {
	t.Helper()
	fac := colorscheme.GsettingsFactoryWithEnv(f, gnome, f.sleep)
	if factory == "plasma" {
		fac = colorscheme.PlasmaFactoryWithEnv(f, kde, f.sleep)
	}
	b, err := fac.New()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProbes(t *testing.T) {
	t.Parallel()
	x11 := func(desktop string) func(string) string {
		return envOf("XDG_CURRENT_DESKTOP", desktop, "DISPLAY", ":0")
	}
	gs := func(f *fakeDesktop, env func(string) string) registry.Factory[domain.ColorScheme] {
		return colorscheme.GsettingsFactoryWithEnv(f, env, f.sleep)
	}
	plasma := func(f *fakeDesktop, env func(string) string) registry.Factory[domain.ColorScheme] {
		return colorscheme.PlasmaFactoryWithEnv(f, env, f.sleep)
	}
	without := func(tool string) *fakeDesktop { return &fakeDesktop{missing: map[string]bool{tool: true}} }

	type probeCase struct {
		name string
		f    registry.Factory[domain.ColorScheme]
		want registry.FailKind
	}
	cases := []probeCase{
		{"gnome", gs(&fakeDesktop{}, gnome), ""},
		{"window manager", gs(&fakeDesktop{}, x11("")), ""},
		{"sway", gs(&fakeDesktop{}, envOf("XDG_CURRENT_DESKTOP", "sway", "WAYLAND_DISPLAY", "w")), ""},
		{"budgie", gs(&fakeDesktop{}, x11("Budgie:GNOME")), ""},
		{"unity", gs(&fakeDesktop{}, x11("Unity:Unity7:ubuntu")), ""},
		{"tty", gs(&fakeDesktop{}, envOf()), registry.KindNotApplicable},
		{"no gsettings", gs(without("gsettings"), gnome), registry.KindMissing},
		{"old gnome", gs(&fakeDesktop{noKey: true}, gnome), registry.KindNotApplicable},
		{"plasma", plasma(&fakeDesktop{}, kde), ""},
		{"plasma on gnome", plasma(&fakeDesktop{}, gnome), registry.KindNotApplicable},
		{"plasma 4", plasma(&fakeDesktop{}, envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "4")), registry.KindNotApplicable},
		{"plasma 5", plasma(without("kreadconfig6"), envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "5")), ""},
		{"plasma 5 without tools", plasma(without("kwriteconfig5"), envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "5")), registry.KindMissing},
		{"no kreadconfig6", plasma(without("kreadconfig6"), kde), registry.KindMissing},
		{"no apply tool", plasma(without("plasma-apply-colorscheme"), kde), registry.KindMissing},
	}
	for _, d := range []string{"KDE", "XFCE", "X-Cinnamon", "MATE", "LXQt", "LXDE", "COSMIC", "Pantheon", "Deepin", "Enlightenment"} {
		cases = append(cases, probeCase{d, gs(&fakeDesktop{}, x11(d)), registry.KindNotApplicable})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := tc.f.Probe()
			if res.OK != (tc.want == "") || res.Kind != tc.want {
				t.Fatalf("probe = %+v, want kind %q", res, tc.want)
			}
		})
	}
}

func TestColorScheme(t *testing.T) {
	t.Parallel()
	zero := 0
	for _, tc := range []struct {
		name    string
		backend string
		fake    fakeDesktop
		set     domain.ColorSchemePreference // empty only gets
		scheme  domain.ColorSchemePreference
		portal  domain.ColorSchemePreference
		warning string
		wantErr string
		applied []string
		sleeps  int
	}{
		{name: "gsettings get", backend: "gsettings", fake: fakeDesktop{value: "prefer-light"}, scheme: light, portal: light},
		{name: "gsettings dark", backend: "gsettings", fake: fakeDesktop{value: "default"}, set: dark, scheme: dark, portal: dark},
		{name: "gsettings default", backend: "gsettings", fake: fakeDesktop{value: "prefer-dark"}, set: def, scheme: def, portal: def},
		{name: "write ignored", backend: "gsettings", fake: fakeDesktop{value: "default", ignoreSet: true}, set: dark, wantErr: "still default"},
		{name: "unknown value", backend: "gsettings", fake: fakeDesktop{value: "sepia"}, wantErr: "sepia"},
		{name: "old portal", backend: "gsettings", fake: fakeDesktop{value: "prefer-dark", oldPortal: true}, scheme: dark, portal: dark},
		{name: "no portal", backend: "gsettings", fake: fakeDesktop{value: "default", noPortal: true}, set: dark, scheme: dark, warning: "could not check"},
		{name: "no busctl", backend: "gsettings", fake: fakeDesktop{value: "default", missing: map[string]bool{"busctl": true}}, scheme: def, warning: "busctl not found"},
		{name: "slow portal", backend: "gsettings", fake: fakeDesktop{value: "default", portalLag: 2}, set: dark, scheme: dark, portal: dark, sleeps: 2},
		{name: "stuck portal", backend: "gsettings", fake: fakeDesktop{value: "default", portalValue: &zero}, set: dark, scheme: dark, portal: def, warning: "reports default", sleeps: 9},
		{name: "get does not poll", backend: "gsettings", fake: fakeDesktop{value: "prefer-dark", portalValue: &zero}, scheme: dark, portal: def, warning: "reports default"},
		{name: "plasma unset colors", backend: "plasma", scheme: light, portal: light},
		{name: "plasma custom dark", backend: "plasma", fake: fakeDesktop{background: "#101010", portalValue: new(1)}, scheme: dark, portal: dark},
		{name: "plasma keeps custom", backend: "plasma", fake: fakeDesktop{background: "250,250,250,255"}, set: light, scheme: light, portal: light},
		{name: "plasma dark", backend: "plasma", set: dark, scheme: dark, portal: dark, applied: []string{"BreezeDark"}},
		{name: "plasma light", backend: "plasma", fake: fakeDesktop{background: darkBG}, set: light, scheme: light, portal: light, applied: []string{"BreezeLight"}},
		{name: "plasma auto switching", backend: "plasma", fake: fakeDesktop{auto: true}, set: dark, scheme: dark, portal: dark, warning: "automatic day/night", applied: []string{"BreezeDark"}},
		{name: "plasma default", backend: "plasma", set: def, wantErr: "no preference"},
		{name: "plasma write ignored", backend: "plasma", fake: fakeDesktop{ignoreSet: true}, set: dark, wantErr: "still light", applied: []string{"BreezeDark"}},
		{name: "plasma bad color", backend: "plasma", fake: fakeDesktop{background: "nope"}, wantErr: "invalid color"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := tc.fake
			b := newBackend(t, tc.backend, &f)
			var (
				st  domain.ColorSchemeState
				err error
			)
			if tc.set == "" {
				st, err = b.GetColorScheme()
			} else {
				st, err = b.SetColorScheme(tc.set)
			}
			if !slices.Equal(f.applied, tc.applied) {
				t.Errorf("applied = %v, want %v", f.applied, tc.applied)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if st.Backend != tc.backend || st.Scheme != tc.scheme || st.Portal != tc.portal {
				t.Errorf("state = %+v, want scheme=%q portal=%q", st, tc.scheme, tc.portal)
			}
			if got := strings.Join(st.Warnings, "\n"); !strings.Contains(got, tc.warning) || (tc.warning == "") != (got == "") {
				t.Errorf("warnings = %q, want %q", got, tc.warning)
			}
			if f.sleeps != tc.sleeps {
				t.Errorf("sleeps = %d, want %d", f.sleeps, tc.sleeps)
			}
		})
	}
}

func TestPlasma5ColorScheme(t *testing.T) {
	t.Parallel()
	f := &fakeDesktop{}
	env := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "5")
	b, err := colorscheme.PlasmaFactoryWithEnv(f, env, f.sleep).New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.SetColorScheme(domain.ColorSchemeDark)
	if err != nil || st.Scheme != domain.ColorSchemeDark || !slices.Equal(f.applied, []string{"BreezeDark"}) {
		t.Fatalf("state = %+v, applied = %v, err = %v", st, f.applied, err)
	}
}
