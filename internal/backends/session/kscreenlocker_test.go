package session_test

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/session"
	"conf/internal/domain"
	"conf/internal/registry"
)

// fakeLocker emulates the KConfig tools and busctl on top of a key/value store.
type fakeLocker struct {
	missing   string
	store     map[string]string
	reloadErr error
	reloads   []string
	writes    []string
}

func (f *fakeLocker) LookPath(name string) (string, error) {
	if name == f.missing {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (f *fakeLocker) Run(name string, args ...string) (string, error) {
	value := func(flag string) string { return args[slices.Index(args, flag)+1] }
	switch name {
	case "kreadconfig5", "kreadconfig6":
		if v, ok := f.store[value("--key")]; ok {
			return v + "\n", nil
		}
		return value("--default") + "\n", nil
	case "kwriteconfig5", "kwriteconfig6":
		f.writes = append(f.writes, value("--key")+"="+args[len(args)-1])
		f.store[value("--key")] = args[len(args)-1]
		return "", nil
	case "busctl":
		f.reloads = append(f.reloads, strings.Join(args, " "))
		return "", f.reloadErr
	}
	return "", fmt.Errorf("unexpected command: %s %v", name, args)
}

func kdeEnv(k string) string {
	return map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "6", "WAYLAND_DISPLAY": "wayland-0"}[k]
}

func TestKscreenlockerProbe(t *testing.T) {
	t.Parallel()
	gnome := func(string) string { return "GNOME" }
	for name, tc := range map[string]struct {
		getenv  func(string) string
		missing string
		want    registry.FailKind
	}{
		"plasma 6":   {kdeEnv, "", ""},
		"gnome":      {gnome, "", registry.KindNotApplicable},
		"no kconfig": {kdeEnv, "kreadconfig6", registry.KindMissing},
		"no busctl":  {kdeEnv, "busctl", registry.KindMissing},
	} {
		res := session.KscreenlockerFactoryWithEnv(&fakeLocker{missing: tc.missing}, tc.getenv).Probe()
		if res.OK != (tc.want == "") || res.Kind != tc.want {
			t.Errorf("%s: probe = %+v, want kind %q", name, res, tc.want)
		}
	}
}

func TestKscreenlocker(t *testing.T) {
	t.Parallel()
	timeout := func(sec int) func(domain.Session) (domain.SessionState, error) {
		return func(b domain.Session) (domain.SessionState, error) { return b.SetScreenSaverTimeout(sec) }
	}
	mode := func(m string) func(domain.Session) (domain.SessionState, error) {
		return func(b domain.Session) (domain.SessionState, error) { return b.SetScreenSaver(m) }
	}
	status := domain.Session.Status

	for name, tc := range map[string]struct {
		store   map[string]string
		run     func(domain.Session) (domain.SessionState, error)
		sec     int
		writes  []string
		wantErr string
	}{
		"defaults":            {run: status, sec: 300},
		"fractional minutes":  {store: map[string]string{"Timeout": "1.5"}, run: status, sec: 90},
		"autolock off":        {store: map[string]string{"Autolock": "false"}, run: status},
		"zero timeout":        {store: map[string]string{"Timeout": "0"}, run: status},
		"set timeout":         {run: timeout(600), sec: 600, writes: []string{"Timeout=10", "Autolock=true"}},
		"disable by timeout":  {run: timeout(0), writes: []string{"Autolock=false"}},
		"partial minute":      {run: timeout(90), wantErr: "invalid argument: Plasma stores whole minutes"},
		"negative":            {run: timeout(-60), wantErr: "invalid argument"},
		"off keeps timeout":   {run: mode("off"), writes: []string{"Autolock=false"}},
		"on keeps timeout":    {store: map[string]string{"Autolock": "false", "Timeout": "15"}, run: mode("on"), sec: 900, writes: []string{"Autolock=true"}},
		"on restores default": {store: map[string]string{"Timeout": "0"}, run: mode("on"), sec: 300, writes: []string{"Timeout=5", "Autolock=true"}},
		"toggle off":          {run: mode("toggle"), writes: []string{"Autolock=false"}},
		"toggle on":           {store: map[string]string{"Autolock": "false"}, run: mode("toggle"), sec: 300, writes: []string{"Autolock=true"}},
		"bad mode":            {run: mode("maybe"), wantErr: "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeLocker{store: map[string]string{}}
			maps.Copy(f.store, tc.store)
			b, err := session.KscreenlockerFactoryWithEnv(f, kdeEnv).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := tc.run(b)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			} else {
				want := domain.SessionState{Backend: "kscreenlocker", ScreenSaver: tc.sec > 0, ScreenSaverSec: tc.sec}
				if err != nil || !reflect.DeepEqual(st, want) {
					t.Fatalf("state = %+v, %v; want %+v", st, err, want)
				}
			}
			if !slices.Equal(f.writes, tc.writes) {
				t.Errorf("writes = %q, want %q", f.writes, tc.writes)
			}
			wantReload := "--user call org.freedesktop.ScreenSaver /ScreenSaver org.kde.screensaver configure"
			if len(tc.writes) > 0 && !slices.Equal(f.reloads, []string{wantReload}) {
				t.Errorf("reloads = %q", f.reloads)
			}
		})
	}
}

func TestKscreenlockerReloadFailure(t *testing.T) {
	t.Parallel()
	f := &fakeLocker{store: map[string]string{}, reloadErr: errors.New("no such service")}
	b, err := session.KscreenlockerFactoryWithEnv(f, kdeEnv).New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetScreenSaver("off"); err == nil || !strings.Contains(err.Error(), "did not reload") {
		t.Fatalf("expected reload error, got %v", err)
	}
}

func TestKscreenlockerPlasma5(t *testing.T) {
	t.Parallel()
	env := func(k string) string {
		return map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "5"}[k]
	}
	f := &fakeLocker{store: map[string]string{}}
	factory := session.KscreenlockerFactoryWithEnv(f, env)
	if res := factory.Probe(); !res.OK {
		t.Fatalf("probe = %+v", res)
	}
	b, err := factory.New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.SetScreenSaverTimeout(600)
	if err != nil || !st.ScreenSaver || st.ScreenSaverSec != 600 {
		t.Fatalf("state = %+v, %v", st, err)
	}
	if want := []string{"Timeout=10", "Autolock=true"}; !slices.Equal(f.writes, want) {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}
	const configure = "--user call org.freedesktop.ScreenSaver /ScreenSaver org.kde.screensaver configure"
	if !slices.Contains(f.reloads, configure) {
		t.Errorf("busctl ran %q, want %q", f.reloads, configure)
	}
}
