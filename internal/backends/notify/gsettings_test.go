package notify_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/notify"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// switchFake emulates one boolean key, reached through gsettings or Budgie's D-Bus interface.
type switchFake struct {
	key     string // "schema key" for gsettings
	value   bool
	toggles int
	locked  bool
	down    bool
}

func (f *switchFake) LookPath(name string) (string, error) { return name, nil }

func (f *switchFake) Run(name string, args ...string) (string, error) {
	line := strings.Join(args, " ")
	if name == "busctl" {
		switch {
		case f.down:
			return "", errors.New("no such name")
		case strings.HasSuffix(line, " GetDoNotDisturb"):
			if f.value {
				return `{"type":"b","data":[true]}`, nil
			}
			return `{"type":"b","data":[false]}`, nil
		case strings.HasSuffix(line, " ToggleDoNotDisturb"):
			f.toggles++
			if !f.locked {
				f.value = !f.value
			}
			return "", nil
		}
		return "", errors.New("unexpected command: " + line)
	}
	switch {
	case args[0] == "list-schemas":
		schema, _, _ := strings.Cut(f.key, " ")
		return schema + "\n", nil
	case args[0] == "get" && args[1]+" "+args[2] == f.key:
		if f.value {
			return "true\n", nil
		}
		return "false\n", nil
	case args[0] == "set" && args[1]+" "+args[2] == f.key:
		if !f.locked {
			f.value = args[3] == "true"
		}
		return "", nil
	}
	return "", errors.New("unexpected command: " + line)
}

func TestDesktopSwitches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop, key string
		factory            func(execx.Runner, func(string) string) registry.Factory[domain.Notify]
		active             bool // stored value while notifications are shown
	}{
		{"cinnamon", "X-Cinnamon", "org.cinnamon.desktop.notifications display-notifications", adapt(notify.CinnamonFactoryWithEnv), true},
		{"mate", "MATE", "org.mate.NotificationDaemon do-not-disturb", adapt(notify.MateFactoryWithEnv), false},
		{"pantheon", "Pantheon", "io.elementary.notifications do-not-disturb", adapt(notify.PantheonFactoryWithEnv), false},
		{"budgie", "Budgie:GNOME", "", adapt(notify.BudgieFactoryWithEnv), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &switchFake{key: tc.key, value: tc.active}
			env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop}[k] }
			fac := tc.factory(f, env)
			if res := fac.Probe(); !res.OK || fac.Name != tc.name {
				t.Fatalf("%s: probe = %+v", fac.Name, res)
			}
			if res := tc.factory(f, func(string) string { return "KDE" }).Probe(); res.Kind != registry.KindNotApplicable {
				t.Fatalf("probe on KDE = %+v", res)
			}
			b := mustNew(t, fac)
			for _, step := range []struct {
				mode string
				want bool
			}{{"on", true}, {"on", true}, {"toggle", false}, {"off", false}, {"toggle", true}} {
				got, err := b.SetPaused(step.mode)
				if err != nil || got != step.want || (f.value != tc.active) != step.want {
					t.Fatalf("SetPaused(%q) = %v, %v, stored %v", step.mode, got, err, f.value)
				}
				if st, err := b.Status(); err != nil || st.Paused != step.want || st.Backend != tc.name {
					t.Fatalf("Status() = %+v, %v", st, err)
				}
			}
			if tc.name == "budgie" && f.toggles != 3 {
				t.Fatalf("toggles = %d, want 3", f.toggles)
			}
			if err := b.CloseAll(); err == nil {
				t.Fatal("CloseAll succeeded")
			}
			f.locked = true
			if _, err := b.SetPaused("off"); err == nil {
				t.Fatal("reported success for an ignored write")
			}
		})
	}
}

func adapt[G ~func(string) string](f func(execx.Runner, G) registry.Factory[domain.Notify]) func(execx.Runner, func(string) string) registry.Factory[domain.Notify] {
	return func(r execx.Runner, env func(string) string) registry.Factory[domain.Notify] { return f(r, env) }
}

func TestBudgieProbes(t *testing.T) {
	t.Parallel()
	budgie := func(string) string { return "Budgie:GNOME" }
	f := &switchFake{key: "org.gnome.desktop.notifications show-banners", down: true}
	if res := notify.BudgieFactoryWithEnv(f, budgie).Probe(); res.Kind != registry.KindUnreachable {
		t.Errorf("stopped server: probe = %+v", res)
	}
	if res := notify.GsettingsFactoryWithEnv(f, budgie).Probe(); res.Kind != registry.KindNotApplicable {
		t.Errorf("GNOME switch on Budgie: probe = %+v", res)
	}
}
