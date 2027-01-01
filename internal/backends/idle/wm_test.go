package idle_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/idleservice/idleservicetest"
)

func wmEnv(t *testing.T, vars ...string) func(string) string {
	t.Helper()
	env := map[string]string{"XDG_CONFIG_HOME": t.TempDir()}
	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	return func(k string) string { return env[k] }
}

func wmUnit(t *testing.T, getenv func(string) string, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(getenv("XDG_CONFIG_HOME"), "systemd", "user", "conf-idle-"+name+".service"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func wmBoth(sec int) domain.IdleTimeoutUpdate {
	return domain.IdleTimeoutUpdate{ACSec: &sec, BatterySec: &sec}
}

type wmBuild func(execx.Runner, func(string) string) registry.Factory[domain.IdleTimer]

func TestWMProbe(t *testing.T) {
	t.Parallel()
	x11 := []string{"DISPLAY=:0", "XDG_CURRENT_DESKTOP=dwm"}
	sway := []string{"WAYLAND_DISPLAY=wayland-1", "XDG_CURRENT_DESKTOP=sway"}
	tests := []struct {
		name      string
		build     wmBuild
		env       []string
		missing   string
		noManager bool
		want      registry.FailKind
	}{
		{"swayidle on sway", idle.SwayidleSleepFactoryWithEnv, sway, "", false, ""},
		{"swayidle on X11", idle.SwayidleSleepFactoryWithEnv, x11, "", false, registry.KindNotApplicable},
		{"xidlehook on X11", idle.XidlehookSleepFactoryWithEnv, x11, "", false, ""},
		{"xautolock on LXDE", idle.XautolockSleepFactoryWithEnv, []string{"DISPLAY=:0", "XDG_CURRENT_DESKTOP=LXDE"}, "", false, ""},
		{"xautolock on Wayland", idle.XautolockSleepFactoryWithEnv, sway, "", false, registry.KindNotApplicable},
		{"XFCE", idle.XidlehookSleepFactoryWithEnv, []string{"DISPLAY=:0", "XDG_CURRENT_DESKTOP=XFCE"}, "", false, registry.KindNotApplicable},
		{"GNOME Wayland", idle.SwayidleSleepFactoryWithEnv, []string{"WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP=ubuntu:GNOME"}, "", false, registry.KindNotApplicable},
		{"COSMIC", idle.SwayidleScreenOffFactoryWithEnv, []string{"WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP=COSMIC"}, "", false, registry.KindNotApplicable},
		{"no tool", idle.XidlehookSleepFactoryWithEnv, x11, "xidlehook", false, registry.KindMissing},
		{"no wlopm on river", idle.SwayidleScreenOffFactoryWithEnv, []string{"WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP=river"}, "wlopm", false, registry.KindMissing},
		{"no user manager", idle.SwayidleSleepFactoryWithEnv, sway, "", true, registry.KindNotApplicable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := idleservicetest.New()
			f.Missing[tc.missing], f.NoManager = true, tc.noManager
			res := tc.build(f, wmEnv(t, tc.env...)).Probe()
			if res.OK != (tc.want == "") || res.Kind != tc.want {
				t.Fatalf("probe = %+v, want kind %q", res, tc.want)
			}
		})
	}
}

func TestWMSleep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		build wmBuild
		env   []string
		want  string
	}{
		{"swayidle", idle.SwayidleSleepFactoryWithEnv, []string{"WAYLAND_DISPLAY=w"}, `ExecStart=/usr/bin/swayidle -C /dev/null timeout 600 "if pgrep`},
		{"xidlehook", idle.XidlehookSleepFactoryWithEnv, []string{"DISPLAY=:0"}, `ExecStart=/usr/bin/xidlehook --detect-sleep --timer 600 "if pgrep`},
		{"xautolock", idle.XautolockSleepFactoryWithEnv, []string{"DISPLAY=:0"}, `ExecStart=/usr/bin/xautolock -time 10 -locker "if pgrep`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, getenv := idleservicetest.New(), wmEnv(t, tc.env...)
			f.Output["/usr/bin/xidlehook"] = "--detect-sleep"
			timer, err := tc.build(f, getenv).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := timer.SetTimeouts(wmBoth(600))
			if err != nil || st.ACSec != 600 || st.BatterySec != 600 || st.Backend != tc.name {
				t.Fatalf("set = %+v, %v", st, err)
			}
			if unit := wmUnit(t, getenv, "sleep"); !strings.Contains(unit, tc.want) || !strings.Contains(unit, "suspend") {
				t.Fatalf("unit:\n%s", unit)
			}
			// graphical-session.target is not active, so the user must be told what to add.
			if !strings.Contains(strings.Join(st.Warnings, "\n"), "conf-idle.target") {
				t.Errorf("warnings = %q", st.Warnings)
			}
			if st, err = timer.SetTimeouts(wmBoth(0)); err != nil || st.ACSec != 0 || f.Active["conf-idle-sleep.service"] {
				t.Fatalf("disable = %+v, %v", st, err)
			}
		})
	}
}

func TestWMSleepWarnings(t *testing.T) {
	t.Parallel()
	f, getenv := idleservicetest.New(), wmEnv(t, "DISPLAY=:0")
	for _, locker := range []string{"slock", "xsecurelock", "betterlockscreen", "i3lock", "xlock", "physlock"} {
		f.Missing[locker] = true
	}
	f.SessionTarget = true
	f.Procs["hypridle"] = "42\n"
	timer, err := idle.XidlehookSleepFactoryWithEnv(f, getenv).New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := timer.SetTimeouts(wmBoth(60))
	warnings := strings.Join(st.Warnings, "\n")
	if err != nil || !strings.Contains(warnings, "without locking") || !strings.Contains(warnings, "hypridle") || strings.Contains(warnings, "conf-idle.target") {
		t.Fatalf("warnings = %q, %v", warnings, err)
	}
	if !strings.Contains(wmUnit(t, getenv, "sleep"), `"/usr/bin/systemctl suspend"`) {
		t.Error("expected a plain suspend")
	}

	f.Active["conf-idle-sleep.service"] = false
	st, err = timer.Status()
	if err != nil || st.ACSec != 0 || !strings.Contains(strings.Join(st.Warnings, "\n"), "not running") {
		t.Fatalf("stopped service: %+v, %v", st, err)
	}
}

func TestWMRejected(t *testing.T) {
	t.Parallel()
	ac, battery := 60, 120
	for name, update := range map[string]domain.IdleTimeoutUpdate{
		"seconds":  wmBoth(90),
		"too long": wmBoth(3660),
		"split":    {ACSec: &ac, BatterySec: &battery},
		"ac only":  {ACSec: &ac},
		"negative": wmBoth(-1),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := idleservicetest.New()
			timer, err := idle.XautolockSleepFactoryWithEnv(f, wmEnv(t, "DISPLAY=:0")).New()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := timer.SetTimeouts(update); err == nil || !strings.HasPrefix(err.Error(), "invalid argument:") || len(f.Calls) != 0 {
				t.Fatalf("err = %v, calls %q", err, f.Calls)
			}
		})
	}
}

func TestWMScreenOff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		desktop, off, on string
	}{
		{"sway", `/usr/bin/swaymsg 'output * power off'`, `resume "/usr/bin/swaymsg 'output * power on'"`},
		{"Hyprland", `hl.dsp.dpms({ action = \"disable\" })`, `dispatch dpms on"`},
		{"niri", `msg action power-off-monitors`, `resume "/usr/bin/niri msg action power-on-monitors"`},
		{"labwc:wlroots", `/usr/bin/wlopm --off '*'`, `resume "/usr/bin/wlopm --on '*'"`},
	}
	for _, tc := range tests {
		t.Run(tc.desktop, func(t *testing.T) {
			t.Parallel()
			f, getenv := idleservicetest.New(), wmEnv(t, "WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP="+tc.desktop)
			timer, err := idle.SwayidleScreenOffFactoryWithEnv(f, getenv).New()
			if err != nil {
				t.Fatal(err)
			}
			if st, err := timer.SetTimeouts(wmBoth(300)); err != nil || st.ACSec != 300 {
				t.Fatalf("set = %+v, %v", st, err)
			}
			unit := wmUnit(t, getenv, "screen-off")
			if !strings.Contains(unit, tc.off) || !strings.Contains(unit, tc.on) {
				t.Fatalf("unit:\n%s", unit)
			}
		})
	}
}
