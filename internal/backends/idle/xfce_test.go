package idle

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/tools/xfconf/xfconftest"
)

func xfceEnv(desktop string) func(string) string {
	return func(k string) string {
		return map[string]string{"XDG_CURRENT_DESKTOP": desktop, "DISPLAY": ":0"}[k]
	}
}

func xfceRunner(version string) *xfconftest.Runner {
	return &xfconftest.Runner{
		Owners: []string{xfcePowerBus},
		Output: map[string]string{"xfce4-power-manager --version": "Xfce Power Manager " + version + "\n"},
		Props:  map[string][]string{},
	}
}

func TestXfceProbe(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop string
		runner        *xfconftest.Runner
		want          bool
	}{
		{name: "running", desktop: "XFCE", runner: xfceRunner("4.20.0"), want: true},
		{name: "other desktop", desktop: "GNOME", runner: xfceRunner("4.20.0")},
		{name: "not installed", desktop: "XFCE", runner: &xfconftest.Runner{Missing: []string{xfcePowerTool}}},
		{name: "not running", desktop: "XFCE", runner: &xfconftest.Runner{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := XfceSleepFactoryWithEnv(tc.runner, xfceEnv(tc.desktop)).Probe(); got.OK != tc.want {
				t.Errorf("Probe = %+v, want OK %v", got, tc.want)
			}
		})
	}
}

func TestXfceIdle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, version string
		sleep         bool
		props         map[string]string
		start         [2]int
		update        domain.IdleTimeoutUpdate
		want          [2]int
		wantErr       string
	}{
		{name: "screen-off defaults", version: "4.20.0", start: [2]int{600, 300},
			update: domain.IdleTimeoutUpdate{ACSec: new(120)}, want: [2]int{120, 300}},
		{name: "screen-off never", version: "4.20.0", start: [2]int{600, 300},
			update: domain.IdleTimeoutUpdate{ACSec: new(0), BatterySec: new(0)}},
		{name: "enable keeps other source never", version: "4.20.0", props: map[string]string{"dpms-enabled": "false"},
			update: domain.IdleTimeoutUpdate{ACSec: new(1200)}, want: [2]int{1200, 0}},
		{name: "legacy blanking counts and is cleared", version: "4.18.4", props: map[string]string{"blank-on-ac": "2"}, start: [2]int{120, 300},
			update: domain.IdleTimeoutUpdate{ACSec: new(900), BatterySec: new(60)}, want: [2]int{900, 60}},
		{name: "screen-off seconds", version: "4.20.0", start: [2]int{600, 300},
			update: domain.IdleTimeoutUpdate{ACSec: new(90)}, wantErr: "invalid argument"},
		{name: "sleep never by default", version: "4.20.0", sleep: true,
			update: domain.IdleTimeoutUpdate{ACSec: new(300)}, want: [2]int{300, 0}},
		{name: "legacy sleep never is 14", version: "4.18.4", sleep: true, props: map[string]string{"inactivity-on-ac": "30"}, start: [2]int{1800, 0},
			update: domain.IdleTimeoutUpdate{ACSec: new(0)}},
		{name: "legacy sleep too short", version: "4.18.4", sleep: true,
			update: domain.IdleTimeoutUpdate{ACSec: new(600)}, wantErr: "at least 15"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := xfceRunner(tc.version)
			for k, v := range tc.props {
				r.Props[xfcePowerChannel+" "+xfcePowerProperty(k)] = []string{v}
			}
			factory := XfceScreenOffFactoryWithEnv
			if tc.sleep {
				factory = XfceSleepFactoryWithEnv
			}
			timer, err := factory(r, xfceEnv("XFCE")).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := timer.Status()
			if err != nil || [2]int{st.ACSec, st.BatterySec} != tc.start {
				t.Fatalf("Status = %+v, %v; want %v", st, err, tc.start)
			}
			st, err = timer.SetTimeouts(tc.update)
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

func TestXfceIdleWriteFailure(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	r := xfceRunner("4.20.0")
	r.Fail = map[string]error{"xfconf-query -c xfce4-power-manager -p /xfce4-power-manager/inactivity-on-ac -n": boom}
	timer, err := XfceSleepFactoryWithEnv(r, xfceEnv("XFCE")).New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := timer.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(60)}); !errors.Is(err, boom) {
		t.Errorf("error = %v, want %v", err, boom)
	}
}
