package idle_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/registry"
)

// fakeDesktop emulates gsettings, kreadconfig6/kwriteconfig6 and xset on top of a key/value store.
type fakeDesktop struct {
	missing   map[string]bool
	store     map[string]string
	noDPMS    bool
	vm        bool
	reloads   int
	reloadErr error
	writes    []string
}

func (f *fakeDesktop) LookPath(name string) (string, error) {
	if f.missing[name] {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (f *fakeDesktop) set(key, value string) {
	f.writes = append(f.writes, key+"="+value)
	f.store[key] = value
}

func (f *fakeDesktop) Run(name string, args ...string) (string, error) {
	flag := func(name string) string {
		if i := slices.Index(args, name); i >= 0 {
			return args[i+1]
		}
		return ""
	}
	kdeKey := func() string { return args[3] + "/" + args[5] + "/" + flag("--key") }
	switch name {
	case "gsettings":
		switch args[0] {
		case "list-schemas":
			return "org.gnome.desktop.session\norg.gnome.settings-daemon.plugins.power\n", nil
		case "get":
			return f.store[args[2]] + "\n", nil
		case "set":
			f.set(args[2], args[3])
			return "", nil
		}
	case "kreadconfig6":
		if v, ok := f.store[kdeKey()]; ok {
			return v + "\n", nil
		}
		return flag("--default") + "\n", nil
	case "kwriteconfig6":
		f.set(kdeKey(), args[len(args)-1])
		return "", nil
	case "systemd-detect-virt":
		if f.vm {
			return "", nil
		}
		return "", errors.New("exit status 1")
	case "busctl":
		f.reloads++
		return "", f.reloadErr
	case "xset":
		if f.noDPMS {
			return "  Server does not have the DPMS Extension\n", nil
		}
		switch args[0] {
		case "q":
			return fmt.Sprintf("DPMS (Display Power Management Signaling):\n  %s\n  DPMS is %s\n", f.store["stages"], f.store["dpms"]), nil
		case "dpms":
			f.store["stages"] = fmt.Sprintf("Standby: %s    Suspend: %s    Off: %s", args[1], args[2], args[3])
			return "", nil
		case "+dpms":
			f.store["dpms"] = "Enabled"
			return "", nil
		case "-dpms":
			f.store["dpms"] = "Disabled"
			return "", nil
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

func both(sec int) domain.IdleTimeoutUpdate {
	return domain.IdleTimeoutUpdate{ACSec: &sec, BatterySec: &sec}
}

func mustNew(t *testing.T, f registry.Factory[domain.IdleTimer]) domain.IdleTimer {
	t.Helper()
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertTimeouts(t *testing.T, st domain.IdleTimeouts, err error, ac, battery int) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if st.ACSec != ac || st.BatterySec != battery || st.Backend == "" {
		t.Fatalf("timeouts = %+v, want ac=%d battery=%d", st, ac, battery)
	}
}

func TestProbes(t *testing.T) {
	t.Parallel()
	gnome := envOf("XDG_CURRENT_DESKTOP", "ubuntu:GNOME", "WAYLAND_DISPLAY", "wayland-0", "DISPLAY", ":0")
	kde := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "6", "DISPLAY", ":0")
	kde4 := envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "4")
	x11 := envOf("DISPLAY", ":0")
	full := &fakeDesktop{}
	bare := &fakeDesktop{missing: map[string]bool{"gsettings": true, "kwriteconfig6": true, "xset": true}}

	for _, tc := range []struct {
		name string
		f    registry.Factory[domain.IdleTimer]
		want registry.FailKind
	}{
		{"gnome screen-off", idle.GsettingsScreenOffFactoryWithEnv(full, gnome), ""},
		{"gnome sleep", idle.GsettingsSleepFactoryWithEnv(full, gnome), ""},
		{"gnome without gsettings", idle.GsettingsSleepFactoryWithEnv(bare, gnome), registry.KindMissing},
		{"gsettings on kde", idle.GsettingsSleepFactoryWithEnv(full, kde), registry.KindNotApplicable},
		{"kde screen-off", idle.PowerdevilScreenOffFactoryWithEnv(full, kde), ""},
		{"kde sleep", idle.PowerdevilSleepFactoryWithEnv(full, kde), ""},
		{"kde without tools", idle.PowerdevilSleepFactoryWithEnv(bare, kde), registry.KindMissing},
		{"plasma 4", idle.PowerdevilSleepFactoryWithEnv(full, kde4), registry.KindNotApplicable},
		{"powerdevil on gnome", idle.PowerdevilSleepFactoryWithEnv(full, gnome), registry.KindNotApplicable},
		{"xset", idle.XsetScreenOffFactoryWithEnv(full, x11), ""},
		{"xset missing", idle.XsetScreenOffFactoryWithEnv(bare, x11), registry.KindMissing},
		{"xset on wayland", idle.XsetScreenOffFactoryWithEnv(full, gnome), registry.KindNotApplicable},
		{"xset without display", idle.XsetScreenOffFactoryWithEnv(full, envOf()), registry.KindNotApplicable},
	} {
		if res := tc.f.Probe(); res.OK != (tc.want == "") || res.Kind != tc.want {
			t.Errorf("%s: probe = %+v, want kind %q", tc.name, res, tc.want)
		}
	}
}

func TestGnomeScreenOff(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{store: map[string]string{"idle-delay": "uint32 300"}}
	b := mustNew(t, idle.GsettingsScreenOffFactoryWithEnv(d, envOf()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 300, 300)
	st, err = b.SetTimeouts(both(0))
	assertTimeouts(t, st, err, 0, 0)

	d.writes = nil
	if _, err := b.SetTimeouts(domain.IdleTimeoutUpdate{BatterySec: new(60)}); err == nil || len(d.writes) != 0 {
		t.Fatalf("battery-only update: err = %v, writes = %v; want rejection", err, d.writes)
	}
}

func TestGnomeSleep(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{store: map[string]string{
		"sleep-inactive-ac-type": "'nothing'", "sleep-inactive-ac-timeout": "3600",
		"sleep-inactive-battery-type": "'hibernate'", "sleep-inactive-battery-timeout": "900",
	}}
	b := mustNew(t, idle.GsettingsSleepFactoryWithEnv(d, envOf()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 0, 900)

	// Enabling sleep writes the timeout before the action, and hibernate is kept.
	st, err = b.SetTimeouts(both(1800))
	assertTimeouts(t, st, err, 1800, 1800)
	want := []string{"sleep-inactive-ac-timeout=1800", "sleep-inactive-ac-type=suspend", "sleep-inactive-battery-timeout=1800"}
	if !slices.Equal(d.writes, want) {
		t.Fatalf("writes = %v, want %v", d.writes, want)
	}

	st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(0)})
	assertTimeouts(t, st, err, 0, 1800)
}

func TestPowerdevilScreenOff(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{store: map[string]string{}}
	b := mustNew(t, idle.PowerdevilScreenOffFactoryWithEnv(d, envOf()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 600, 300) // PowerDevil defaults

	st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(0), BatterySec: new(120)})
	assertTimeouts(t, st, err, 0, 120)
	want := []string{
		"AC/Display/TurnOffDisplayWhenIdle=false",
		"Battery/Display/TurnOffDisplayIdleTimeoutSec=120",
		"Battery/Display/TurnOffDisplayWhenIdle=true",
	}
	if !slices.Equal(d.writes, want) || d.reloads != 1 {
		t.Fatalf("writes = %v, reloads = %d", d.writes, d.reloads)
	}

	d.reloadErr = errors.New("no such service")
	if _, err := b.SetTimeouts(both(600)); err == nil || !strings.Contains(err.Error(), "did not reload") {
		t.Fatalf("expected reload error, got %v", err)
	}
}

func TestPowerdevilSleep(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{store: map[string]string{}}
	b := mustNew(t, idle.PowerdevilSleepFactoryWithEnv(d, envOf()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 900, 600) // PowerDevil defaults
	d.vm = true
	st, err = b.Status()
	assertTimeouts(t, st, err, 0, 0)

	d.store["Battery/SuspendAndShutdown/AutoSuspendAction"] = "2"
	st, err = b.SetTimeouts(both(1200))
	assertTimeouts(t, st, err, 1200, 1200)
	if ac, bat := d.store["AC/SuspendAndShutdown/AutoSuspendAction"], d.store["Battery/SuspendAndShutdown/AutoSuspendAction"]; ac != "1" || bat != "2" {
		t.Fatalf("actions = ac %q battery %q, want sleep and kept hibernate", ac, bat)
	}
	st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(0)})
	assertTimeouts(t, st, err, 0, 1200)
}

func TestXsetScreenOff(t *testing.T) {
	t.Parallel()
	d := &fakeDesktop{store: map[string]string{"stages": "Standby: 900    Suspend: 0    Off: 1200", "dpms": "Enabled"}}
	b := mustNew(t, idle.XsetScreenOffFactoryWithEnv(d, envOf()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 900, 900) // earliest enabled stage blanks the screen
	d.store["dpms"] = "Disabled"
	st, err = b.Status()
	assertTimeouts(t, st, err, 0, 0)

	st, err = b.SetTimeouts(both(600))
	assertTimeouts(t, st, err, 600, 600)
	if want := "Standby: 0    Suspend: 0    Off: 600"; d.store["stages"] != want {
		t.Fatalf("stages = %q, want %q", d.store["stages"], want)
	}
	st, err = b.SetTimeouts(both(0))
	assertTimeouts(t, st, err, 0, 0)
	if _, err := b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(60)}); err == nil {
		t.Fatal("expected xset to reject an AC-only timeout")
	}

	d.noDPMS = true
	if _, err := b.SetTimeouts(both(600)); err == nil || !strings.Contains(err.Error(), "DPMS") {
		t.Fatalf("expected an error without DPMS support, got %v", err)
	}
}
