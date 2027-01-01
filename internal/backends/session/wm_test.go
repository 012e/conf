package session_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/backends/session"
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

func wmUnit(t *testing.T, getenv func(string) string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(getenv("XDG_CONFIG_HOME"), "systemd", "user", "conf-idle-lock.service"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestWMLockProbe(t *testing.T) {
	t.Parallel()
	f := idleservicetest.New()
	x11, wl := wmEnv(t, "DISPLAY=:0"), wmEnv(t, "WAYLAND_DISPLAY=w")
	kde := wmEnv(t, "WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP=KDE")
	if !session.SwayidleFactoryWithEnv(f, wl).Probe().OK || !session.XSSLockFactoryWithEnv(f, x11).Probe().OK {
		t.Fatal("expected both to pass in their session")
	}
	for name, res := range map[string]registry.ProbeResult{
		"swayidle on X11":     session.SwayidleFactoryWithEnv(f, x11).Probe(),
		"xss-lock on Wayland": session.XSSLockFactoryWithEnv(f, wl).Probe(),
		"swayidle on KDE":     session.SwayidleFactoryWithEnv(f, kde).Probe(),
	} {
		if res.OK || res.Kind != registry.KindNotApplicable {
			t.Errorf("%s: %+v", name, res)
		}
	}
}

func TestWMLockSwitching(t *testing.T) {
	t.Parallel()
	f, getenv := idleservicetest.New(), wmEnv(t, "WAYLAND_DISPLAY=w", "XDG_CURRENT_DESKTOP=sway")
	s, err := session.SwayidleFactoryWithEnv(f, getenv).New()
	if err != nil {
		t.Fatal(err)
	}
	expect := func(sec int) func(st any, err error) {
		return func(_ any, err error) {
			t.Helper()
			st, serr := s.Status()
			if err != nil || serr != nil || st.ScreenSaverSec != sec || st.ScreenSaver != (sec > 0) {
				t.Fatalf("state = %+v, %v, %v; want %d", st, err, serr, sec)
			}
		}
	}
	expect(0)(s.SetScreenSaver("off"))
	expect(wmDefault)(s.SetScreenSaver("on"))
	expect(120)(s.SetScreenSaverTimeout(120))
	if unit := wmUnit(t, getenv); !strings.Contains(unit, "timeout 120 ") || !strings.Contains(unit, "swaylock -f -c 000000") {
		t.Fatalf("unit:\n%s", unit)
	}
	expect(0)(s.SetScreenSaver("toggle"))
	expect(120)(s.SetScreenSaver("toggle"))
	expect(0)(s.SetScreenSaverTimeout(0))
	expect(120)(s.SetScreenSaver("on"))

	if _, err := s.SetScreenSaverTimeout(-1); err == nil {
		t.Error("negative timeout accepted")
	}
	if _, err := s.SetScreenSaver("maybe"); err == nil {
		t.Error("bad mode accepted")
	}
	f.Crash = true
	if _, err := s.SetScreenSaverTimeout(60); err == nil {
		t.Fatal("expected the failed start to be reported")
	}
	if !strings.Contains(wmUnit(t, getenv), "TimeoutSec=120") {
		t.Error("previous unit not restored")
	}
}

const wmDefault = 300

func TestWMLockNeedsLocker(t *testing.T) {
	t.Parallel()
	f, getenv := idleservicetest.New(), wmEnv(t, "WAYLAND_DISPLAY=w")
	for _, name := range []string{"swaylock", "waylock", "gtklock", "hyprlock"} {
		f.Missing[name] = true
	}
	s, err := session.SwayidleFactoryWithEnv(f, getenv).New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetScreenSaver("on"); err == nil || !strings.Contains(err.Error(), "install one of swaylock") {
		t.Fatalf("err = %v", err)
	}
}

func TestWMXSSLock(t *testing.T) {
	t.Parallel()
	f, getenv := idleservicetest.New(), wmEnv(t, "DISPLAY=:0", "XDG_SESSION_ID=3", "XDG_CURRENT_DESKTOP=i3")
	s, err := session.XSSLockFactoryWithEnv(f, getenv).New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.SetScreenSaverTimeout(600)
	if err != nil || st.Backend != "xss-lock" || st.ScreenSaverSec != 600 {
		t.Fatalf("set = %+v, %v", st, err)
	}
	want := `"/usr/bin/xset s 600; exec /usr/bin/xss-lock $${XDG_SESSION_ID:+-s \"$$XDG_SESSION_ID\"} -- /usr/bin/i3lock -n -c 000000"`
	if unit := wmUnit(t, getenv); !strings.Contains(unit, want) {
		t.Fatalf("unit:\n%s", unit)
	}
	if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "systemctl --user restart conf-idle.target") {
		t.Errorf("the user must be told how to keep locking after the next login: %q", st.Warnings)
	}
	f.Active["conf-idle-lock.service"] = false
	if st, err := s.Status(); err != nil || st.ScreenSaver || len(st.Warnings) != 1 {
		t.Errorf("a stopped service must be reported: %+v, %v", st, err)
	}
	f.SessionTarget = true
	if st, err := s.SetScreenSaverTimeout(600); err != nil || len(st.Warnings) != 0 {
		t.Errorf("unexpected warnings: %q, %v", st.Warnings, err)
	}
}
