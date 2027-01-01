package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/tools/xfconf/xfconftest"
)

// desktopTestHome writes content to name below a fresh home and config directory.
func desktopTestHome(t *testing.T, desktop, name, content string) (func(string) string, func() (string, error)) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": desktop, "XDG_CONFIG_HOME": dir, "XDG_CONFIG_DIRS": dir + "/none", "DISPLAY": ":0"}
	return func(k string) string { return env[k] }, func() (string, error) { return dir, nil }
}

type desktopSessionStep struct {
	name    string
	run     func(domain.Session) (domain.SessionState, error)
	on      bool
	sec     int
	wantErr string
}

func desktopSessionTimeout(sec int) func(domain.Session) (domain.SessionState, error) {
	return func(s domain.Session) (domain.SessionState, error) { return s.SetScreenSaverTimeout(sec) }
}

func desktopSessionMode(mode string) func(domain.Session) (domain.SessionState, error) {
	return func(s domain.Session) (domain.SessionState, error) { return s.SetScreenSaver(mode) }
}

// runDesktopSession applies the steps in order to one backend.
func runDesktopSession(t *testing.T, b domain.Session, steps []desktopSessionStep) {
	t.Helper()
	for _, step := range steps {
		st, err := step.run(b)
		if step.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), step.wantErr) {
				t.Fatalf("%s: error = %v, want %q", step.name, err, step.wantErr)
			}
			continue
		}
		if err != nil || st.ScreenSaver != step.on || st.ScreenSaverSec != step.sec {
			t.Fatalf("%s: state = %+v, %v; want %v %d", step.name, st, err, step.on, step.sec)
		}
	}
}

func TestLxqtSession(t *testing.T) {
	t.Parallel()
	const conf = "lxqt/lxqt-powermanagement.conf"
	getenv, home := desktopTestHome(t, "LXQt", conf, "[General]\nenableIdlenessWatcher=true\n")
	b, err := LxqtFactoryWithEnv(&xfconftest.Runner{}, getenv, home).New()
	if err != nil {
		t.Fatal(err)
	}
	runDesktopSession(t, b, []desktopSessionStep{
		{name: "set", run: desktopSessionTimeout(300), on: true, sec: 300},
		{name: "off", run: desktopSessionMode("off")},
		{name: "on keeps time", run: desktopSessionMode("toggle"), on: true, sec: 300},
		{name: "disable", run: desktopSessionTimeout(0)},
		{name: "too long", run: desktopSessionTimeout(3600), wantErr: "invalid argument"},
		{name: "bad mode", run: desktopSessionMode("maybe"), wantErr: "invalid"},
	})

	getenv, home = desktopTestHome(t, "LXQt", conf, "[General]\nenableIdlenessWatcher=true\nidlenessACAction=4\n")
	b, err = LxqtFactoryWithEnv(&xfconftest.Runner{}, getenv, home).New()
	if err != nil {
		t.Fatal(err)
	}
	runDesktopSession(t, b, []desktopSessionStep{{name: "sleep takes the slot", run: desktopSessionTimeout(300), wantErr: "set to sleep"}})

	for version, wantErr := range map[string]string{"2.1.0": "turns the screen off", "2.4.0": ""} {
		getenv, home = desktopTestHome(t, "LXQt", conf, "[General]\nenableIdlenessWatcher=true\nidlenessACAction=5\n")
		r := &xfconftest.Runner{Output: map[string]string{"lxqt-powermanagement --version": "lxqt-powermanagement " + version + "\n"}}
		b, err = LxqtFactoryWithEnv(r, getenv, home).New()
		if err != nil {
			t.Fatal(err)
		}
		runDesktopSession(t, b, []desktopSessionStep{{name: version + " screen-off takes the slot", run: desktopSessionTimeout(300), on: true, sec: 300, wantErr: wantErr}})
	}
}

func TestXfceSession(t *testing.T) {
	t.Parallel()
	env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": "XFCE"}[k] }
	if res := XfceFactoryWithEnv(&xfconftest.Runner{}, env).Probe(); res.OK {
		t.Errorf("Probe without the daemon = %+v", res)
	}
	r := &xfconftest.Runner{Owners: []string{"org.xfce.ScreenSaver"}}
	factory := XfceFactoryWithEnv(r, env)
	if res := factory.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	runDesktopSession(t, b, []desktopSessionStep{
		{name: "set", run: desktopSessionTimeout(600), on: true, sec: 600},
		{name: "off", run: desktopSessionMode("off")},
		{name: "on keeps delay", run: desktopSessionMode("on"), on: true, sec: 600},
		{name: "disable", run: desktopSessionTimeout(0)},
		{name: "seconds", run: desktopSessionTimeout(90), wantErr: "invalid argument"},
	})
	r.Fail = map[string]error{"xfconf-query -c xfce4-screensaver -p /saver/idle-activation/enabled -n": errors.New("boom")}
	runDesktopSession(t, b, []desktopSessionStep{{name: "write fails", run: desktopSessionMode("on"), wantErr: "boom"}})
}

func TestXscreensaverSession(t *testing.T) {
	t.Parallel()
	getenv, home := desktopTestHome(t, "LXDE", ".xscreensaver", "mode:\trandom\n")
	r := &xfconftest.Runner{}
	b, err := XscreensaverFactoryWithEnv(r, getenv, home).New()
	if err != nil {
		t.Fatal(err)
	}
	runDesktopSession(t, b, []desktopSessionStep{
		{name: "set", run: desktopSessionTimeout(900), on: true, sec: 900},
		{name: "off", run: desktopSessionMode("off")},
		{name: "on", run: desktopSessionMode("on"), on: true, sec: 900},
		{name: "short", run: desktopSessionTimeout(30), wantErr: "invalid argument"},
	})
	r.Fail = map[string]error{"xscreensaver-command -deactivate": errors.New("boom")}
	runDesktopSession(t, b, []desktopSessionStep{{name: "reload fails", run: desktopSessionMode("off"), wantErr: "did not reload"}})
}
