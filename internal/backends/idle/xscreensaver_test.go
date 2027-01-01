package idle

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/tools/xfconf/xfconftest"
)

func TestXscreensaverScreenOff(t *testing.T) {
	t.Parallel()
	sec := func(v int) *domain.IdleTimeoutUpdate { return &domain.IdleTimeoutUpdate{ACSec: &v, BatterySec: &v} }
	for _, tc := range []struct {
		name, file string
		update     *domain.IdleTimeoutUpdate
		fail       error
		want       int
		wantErr    string
		wantCall   string
	}{
		{name: "set", update: sec(300), want: 300, wantCall: "xset dpms 0 0 300"},
		{name: "disable", file: "dpmsEnabled: True\ndpmsOff: 0:05:00\ndpmsStandby: 0:00:00\ndpmsSuspend: 0:00:00\n",
			update: sec(0), wantCall: "xset -dpms"},
		{name: "saver disabled", file: "mode: off\n", update: sec(300), wantErr: "disabled"},
		{name: "too short", update: sec(5), wantErr: "invalid argument"},
		{name: "reload fails", update: sec(300), fail: errors.New("boom"), wantErr: "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".xscreensaver"), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			r := &xfconftest.Runner{}
			if tc.fail != nil {
				r.Fail = map[string]error{"xscreensaver-command": tc.fail}
			}
			timer, err := XscreensaverScreenOffFactoryWithEnv(r, xfceEnv("LXDE"), func() (string, error) { return dir, nil }).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := timer.SetTimeouts(*tc.update)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || st.ACSec != tc.want {
				t.Fatalf("SetTimeouts = %+v, %v; want %d", st, err, tc.want)
			}
			if !slices.Contains(r.Calls, tc.wantCall) {
				t.Errorf("calls = %q, want %q", r.Calls, tc.wantCall)
			}
		})
	}
}
