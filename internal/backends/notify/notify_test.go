package notify_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"conf/internal/backends/notify"
	"conf/internal/domain"
	"conf/internal/registry"
)

// fakeDesktop emulates gsettings, kreadconfig6/kwriteconfig6 and swaync-client around one setting each.
type fakeDesktop struct {
	missing map[string]bool
	banners string // GNOME show-banners
	until   string // Plasma [DoNotDisturb] Until
	dnd     bool   // swaync
	down    bool   // swaync daemon does not answer
	stopped bool   // nothing owns the swaync bus name
	locked  bool   // writes succeed without changing anything
	writes  []string
}

func (f *fakeDesktop) LookPath(name string) (string, error) {
	if f.missing[name] {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (f *fakeDesktop) Run(name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	switch name {
	case "gsettings":
		switch args[0] {
		case "list-schemas":
			return "org.gnome.desktop.notifications\n", nil
		case "get":
			return f.banners + "\n", nil
		case "set":
			f.writes = append(f.writes, line)
			if !f.locked {
				f.banners = args[3]
			}
			return "", nil
		}
	case "kreadconfig5", "kreadconfig6":
		return f.until + "\n", nil
	case "kwriteconfig5", "kwriteconfig6":
		f.writes = append(f.writes, line)
		switch {
		case f.locked:
		case slices.Contains(args, "--delete"):
			f.until = ""
		default:
			f.until = args[len(args)-1]
		}
		return "", nil
	case "busctl":
		if slices.Contains(args, "emit") {
			f.writes = append(f.writes, line)
		}
		return fmt.Sprintf(`{"type":"b","data":[%t]}`, !f.stopped), nil
	case "swaync-client":
		if f.stopped {
			return "", errors.New("must not start a stopped daemon")
		}
		if len(args) != 2 || args[1] != "--skip-wait" {
			break
		}
		if f.down {
			return "", errors.New("exit status 1")
		}
		switch args[0] {
		case "--get-dnd":
		case "--dnd-on", "--dnd-off":
			f.writes = append(f.writes, line)
			if !f.locked {
				f.dnd = args[0] == "--dnd-on"
			}
		case "--close-all":
			f.writes = append(f.writes, line)
			return "", nil
		default:
			return "", fmt.Errorf("unexpected command: %s", line)
		}
		return fmt.Sprint(f.dnd), nil
	}
	return "", fmt.Errorf("unexpected command: %s", line)
}

func envOf(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

var now = time.Date(2027, time.March, 5, 9, 7, 3, 0, time.FixedZone("test", 2*60*60))

func factories(d *fakeDesktop) map[string]registry.Factory[domain.Notify] {
	return map[string]registry.Factory[domain.Notify]{
		"gsettings": notify.GsettingsFactoryWithEnv(d, envOf("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")),
		"plasma":    notify.PlasmaFactoryWithEnv(d, envOf("XDG_CURRENT_DESKTOP", "KDE"), func() time.Time { return now }),
		"swaync":    notify.SwayncFactory(d),
	}
}

func mustNew(t *testing.T, f registry.Factory[domain.Notify]) domain.Notify {
	t.Helper()
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProbes(t *testing.T) {
	t.Parallel()
	gnome := envOf("XDG_CURRENT_DESKTOP", "GNOME")
	kde := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "6")
	kde4 := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "4")
	full := &fakeDesktop{}
	bare := &fakeDesktop{missing: map[string]bool{"gsettings": true, "kwriteconfig6": true, "swaync-client": true}}

	for _, tc := range []struct {
		name string
		f    registry.Factory[domain.Notify]
		want registry.FailKind
	}{
		{"gnome", notify.GsettingsFactoryWithEnv(full, gnome), ""},
		{"gnome without gsettings", notify.GsettingsFactoryWithEnv(bare, gnome), registry.KindMissing},
		{"gsettings on kde", notify.GsettingsFactoryWithEnv(full, kde), registry.KindNotApplicable},
		{"plasma", notify.PlasmaFactoryWithEnv(full, kde, time.Now), ""},
		{"plasma without tools", notify.PlasmaFactoryWithEnv(bare, kde, time.Now), registry.KindMissing},
		{"plasma 4", notify.PlasmaFactoryWithEnv(full, kde4, time.Now), registry.KindNotApplicable},
		{"plasma on gnome", notify.PlasmaFactoryWithEnv(full, gnome, time.Now), registry.KindNotApplicable},
		{"swaync", notify.SwayncFactory(full), ""},
		{"swaync missing", notify.SwayncFactory(bare), registry.KindMissing},
		{"swaync without busctl", notify.SwayncFactory(&fakeDesktop{missing: map[string]bool{"busctl": true}}), ""},
		{"swaync stopped", notify.SwayncFactory(&fakeDesktop{stopped: true}), registry.KindUnreachable},
		{"swaync daemon down", notify.SwayncFactory(&fakeDesktop{down: true}), registry.KindUnreachable},
	} {
		if res := tc.f.Probe(); res.OK != (tc.want == "") || res.Kind != tc.want {
			t.Errorf("%s: probe = %+v, want kind %q", tc.name, res, tc.want)
		}
	}
}

func TestSetPaused(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"gsettings", "plasma", "swaync"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &fakeDesktop{banners: "true"}
			b := mustNew(t, factories(d)[name])
			for _, step := range []struct {
				mode string
				want bool
			}{
				{"pause", true},
				{"on", true},
				{"toggle", false},
				{"toggle", true},
				{"resume", false},
				{"off", false},
			} {
				got, err := b.SetPaused(step.mode)
				if err != nil || got != step.want {
					t.Fatalf("SetPaused(%q) = %v, %v, want %v", step.mode, got, err, step.want)
				}
				st, err := b.Status()
				if err != nil || st.Paused != step.want || st.Backend != name {
					t.Fatalf("Status() after %q = %+v, %v", step.mode, st, err)
				}
			}
		})
	}
}

func TestSetPausedErrors(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"gsettings", "plasma", "swaync"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &fakeDesktop{banners: "true", locked: true}
			b := mustNew(t, factories(d)[name])
			if _, err := b.SetPaused("sometimes"); err == nil || len(d.writes) != 0 {
				t.Fatalf("invalid mode: err = %v, writes = %v", err, d.writes)
			}
			if got, err := b.SetPaused("on"); err == nil || got {
				t.Fatalf("ignored write: SetPaused = %v, %v, want false and an error", got, err)
			}
		})
	}
}

func TestPlasmaUntil(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		until string
		want  bool
	}{
		{"unset", "", false},
		{"future", "2027,3,5,9,7,4", true},
		{"future with milliseconds", "2027,3,5,9,7,3.5", true},
		{"now", "2027,3,5,9,7,3", false},
		{"expired", "2026,12,31,23,59,59", false},
		{"time zone ahead of the clock", "2027,3,5,8,0,0,UTC", true},
		{"unknown time zone", "2028,1,1,0,0,0,Nowhere/City", false},
		{"too few fields", "2028,1,1", false},
		{"out of range", "2028,13,1,0,0,0", false},
		{"garbage", "tomorrow", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, err := mustNew(t, factories(&fakeDesktop{until: tc.until})["plasma"]).Status()
			if err != nil || st.Paused != tc.want {
				t.Fatalf("Status() with Until=%q = %+v, %v, want paused=%v", tc.until, st, err, tc.want)
			}
		})
	}
}

func TestPlasmaWrites(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{}
	b := mustNew(t, factories(d)["plasma"])
	for _, mode := range []string{"on", "off"} {
		if _, err := b.SetPaused(mode); err != nil {
			t.Fatal(err)
		}
	}
	const key = "kwriteconfig6 --file plasmanotifyrc --group DoNotDisturb --key Until "
	const signal = "busctl --user emit /plasmanotifyrc org.kde.kconfig.notify ConfigChanged a{saay} 1 DoNotDisturb 1 5 85 110 116 105 108"
	want := []string{key + "--type string 2028,3,5,09,7,3", signal, key + "--delete", signal}
	if !slices.Equal(d.writes, want) {
		t.Fatalf("writes = %q, want %q", d.writes, want)
	}
}

func TestCloseAll(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		wantErr string
	}{
		{"gsettings", "GNOME offers no way"},
		{"plasma", "KDE Plasma offers no way"},
		{"swaync", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := &fakeDesktop{}
			err := mustNew(t, factories(d)[tc.name]).CloseAll()
			if tc.wantErr == "" {
				if err != nil || !slices.Equal(d.writes, []string{"swaync-client --close-all --skip-wait"}) {
					t.Fatalf("CloseAll() = %v, writes = %q", err, d.writes)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(d.writes) != 0 {
				t.Fatalf("CloseAll() = %v, writes = %q", err, d.writes)
			}
		})
	}
}

func TestPlasma5(t *testing.T) {
	t.Parallel()
	env := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "5")
	for _, missing := range []string{"kwriteconfig5", "busctl"} {
		f := notify.PlasmaFactoryWithEnv(&fakeDesktop{missing: map[string]bool{missing: true}}, env, time.Now)
		if res := f.Probe(); res.Kind != registry.KindMissing || res.Tool != missing {
			t.Errorf("probe without %s = %+v", missing, res)
		}
	}
	d := &fakeDesktop{}
	b := mustNew(t, notify.PlasmaFactoryWithEnv(d, env, func() time.Time { return now }))
	for mode, want := range map[string]bool{"on": true, "off": false} {
		d.writes = nil
		if paused, err := b.SetPaused(mode); err != nil || paused != want {
			t.Fatalf("SetPaused(%s) = %v, %v", mode, paused, err)
		}
		// kwriteconfig5 cannot notify, so the reload signal follows the write.
		if len(d.writes) != 2 || !strings.HasPrefix(d.writes[0], "kwriteconfig5 ") ||
			!strings.HasPrefix(d.writes[1], "busctl --user emit /plasmanotifyrc org.kde.kconfig.notify ") {
			t.Errorf("SetPaused(%s) ran %q", mode, d.writes)
		}
	}
}
