package idle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/tools/xfconf/xfconftest"
)

// lxqtTestEnv is a config home holding the given power settings, with the watcher on.
func lxqtTestEnv(t *testing.T, settings string) (func(string) string, func() (string, error)) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lxqt"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "[General]\nenableIdlenessWatcher=true\n" + settings
	if err := os.WriteFile(filepath.Join(dir, "lxqt", "lxqt-powermanagement.conf"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "LXQt", "XDG_CONFIG_HOME": dir, "XDG_CONFIG_DIRS": dir + "/none", "DISPLAY": ":0"}
	return func(k string) string { return env[k] }, func() (string, error) { return dir, nil }
}

func TestLxqtProbe(t *testing.T) {
	t.Parallel()
	running := &xfconftest.Runner{Owners: []string{"org.lxqt.lxqt-powermanagement"}}
	for _, tc := range []struct {
		name     string
		runner   *xfconftest.Runner
		settings string
		want     bool
	}{
		{name: "running", runner: running, want: true},
		{name: "not running", runner: &xfconftest.Runner{}},
		{name: "watcher off", runner: &xfconftest.Runner{Owners: running.Owners}, settings: "enableIdlenessWatcher=false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			getenv, home := lxqtTestEnv(t, tc.settings)
			if got := LxqtSleepFactoryWithEnv(tc.runner, getenv, home).Probe(); got.OK != tc.want {
				t.Errorf("Probe = %+v, want OK %v", got, tc.want)
			}
		})
	}
}

func TestLxqtIdle(t *testing.T) {
	t.Parallel()
	sec := func(v int) *int { return &v }
	for _, tc := range []struct {
		name, settings string
		sleep, old     bool
		update         domain.IdleTimeoutUpdate
		want           [2]int
		wantErr        string
	}{
		{name: "screen-off", update: domain.IdleTimeoutUpdate{ACSec: sec(300)}, want: [2]int{300, 0}},
		{name: "screen-off replaces monitor action", settings: "idlenessACAction=5\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(0)}},
		{name: "old screen-off", old: true, update: domain.IdleTimeoutUpdate{ACSec: sec(300), BatterySec: sec(90)}, want: [2]int{300, 90}},
		{name: "old screen-off never", old: true, settings: "idlenessACAction=5\nidlenessBatteryAction=5\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(0)}, want: [2]int{0, 900}},
		{name: "old screen-off never keeps lock", old: true, settings: "idlenessACAction=-2\n", update: domain.IdleTimeoutUpdate{ACSec: sec(0)}},
		{name: "old screen-off refuses to replace lock", old: true, settings: "idlenessACAction=-2\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(300)}, wantErr: "already in use"},
		{name: "old screen-off refuses to replace sleep", old: true, settings: "idlenessBatteryAction=4\n",
			update: domain.IdleTimeoutUpdate{BatterySec: sec(300)}, wantErr: "already in use"},
		{name: "old sleep refuses to replace screen-off", old: true, sleep: true, settings: "idlenessACAction=5\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(600)}, wantErr: "turns the screen off"},
		{name: "sleep moves monitor action", sleep: true, settings: "idlenessACAction=5\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(600)}, want: [2]int{600, 0}},
		{name: "screen-off beside lock", settings: "idlenessACAction=-2\n", update: domain.IdleTimeoutUpdate{ACSec: sec(300)}, want: [2]int{300, 0}},
		{name: "screen-off one minute", update: domain.IdleTimeoutUpdate{ACSec: sec(60)}, wantErr: "invalid argument"},
		{name: "sleep", sleep: true, update: domain.IdleTimeoutUpdate{ACSec: sec(600), BatterySec: sec(90)}, want: [2]int{600, 90}},
		{name: "sleep off", sleep: true, settings: "idlenessACAction=4\nidlenessBatteryAction=1\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(0), BatterySec: sec(0)}},
		{name: "sleep refuses to replace lock", sleep: true, settings: "idlenessACAction=-2\n",
			update: domain.IdleTimeoutUpdate{ACSec: sec(600)}, wantErr: "locks the screen"},
		{name: "too long", sleep: true, update: domain.IdleTimeoutUpdate{ACSec: sec(3600)}, wantErr: "invalid argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			getenv, home := lxqtTestEnv(t, tc.settings)
			factory := LxqtScreenOffFactoryWithEnv
			if tc.sleep {
				factory = LxqtSleepFactoryWithEnv
			}
			version := "2.4.0"
			if tc.old {
				version = "2.1.0"
			}
			r := &xfconftest.Runner{Output: map[string]string{
				"lxqt-powermanagement --version": "lxqt-powermanagement " + version + "\nliblxqt   " + version + "\nQt        6.8.2\n",
			}}
			timer, err := factory(r, getenv, home).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := timer.SetTimeouts(tc.update)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || [2]int{st.ACSec, st.BatterySec} != tc.want {
				t.Fatalf("SetTimeouts = %+v, %v; want %v", st, err, tc.want)
			}
		})
	}
}
