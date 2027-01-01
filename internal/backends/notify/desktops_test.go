package notify

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/tools/xfconf/xfconftest"
)

func TestXfceNotify(t *testing.T) {
	t.Parallel()
	env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": "XFCE"}[k] }
	if res := XfceFactoryWithEnv(&xfconftest.Runner{}, env).Probe(); res.OK {
		t.Errorf("Probe without the daemon = %+v", res)
	}
	r := &xfconftest.Runner{Owners: []string{xfceBus}}
	factory := XfceFactoryWithEnv(r, env)
	if res := factory.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		mode string
		want bool
	}{{"on", true}, {"toggle", false}, {"pause", true}, {"off", false}} {
		if got, err := b.SetPaused(step.mode); err != nil || got != step.want {
			t.Fatalf("SetPaused(%s) = %v, %v", step.mode, got, err)
		}
	}
	if _, err := b.SetPaused("maybe"); err == nil {
		t.Error("bad mode accepted")
	}
	if err := b.CloseAll(); err == nil {
		t.Error("CloseAll with the log off reported success")
	}
	r.Props["xfce4-notifyd /notification-log"] = []string{"true"}
	if err := b.CloseAll(); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(r.Calls, func(c string) bool { return strings.HasSuffix(c, "org.xfce.Notifyd.Log Clear") }) {
		t.Errorf("calls = %q", r.Calls)
	}
	r.Fail = map[string]error{"xfconf-query -c xfce4-notifyd -p /do-not-disturb -n": errors.New("boom")}
	if _, err := b.SetPaused("on"); err == nil {
		t.Error("write failure ignored")
	}
}

func TestLxqtNotify(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	env := map[string]string{"XDG_CURRENT_DESKTOP": "LXQt", "XDG_CONFIG_HOME": dir, "XDG_CONFIG_DIRS": dir + "/none"}
	factory := LxqtFactoryWithEnv(&xfconftest.Runner{}, func(k string) string { return env[k] }, func() (string, error) { return dir, nil })
	if res := factory.Probe(); res.OK {
		t.Errorf("Probe without a daemon = %+v", res)
	}
	b, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetPaused("on"); err == nil || !strings.Contains(err.Error(), "log out") {
		t.Fatalf("first write error = %v", err)
	}
	if got, err := b.SetPaused("off"); err != nil || got {
		t.Fatalf("SetPaused(off) = %v, %v", got, err)
	}
	if st, err := b.Status(); err != nil || st.Paused {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	if b.CloseAll() == nil {
		t.Error("CloseAll reported success")
	}
}
