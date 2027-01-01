package session_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/session"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeTimer struct {
	state domain.IdleTimeouts
	err   error
	sets  int
}

func (f *fakeTimer) Status() (domain.IdleTimeouts, error) { return f.state, f.err }

func (f *fakeTimer) SetTimeouts(u domain.IdleTimeoutUpdate) (domain.IdleTimeouts, error) {
	f.sets++
	if u.ACSec != nil {
		f.state.ACSec = *u.ACSec
	}
	if u.BatterySec != nil {
		f.state.BatterySec = *u.BatterySec
	}
	return f.state, f.err
}

func runIdle(t *testing.T, screenOff, sleep *fakeTimer, jsonOut bool, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	reg := func(name string, timer *fakeTimer) *registry.Registry[domain.IdleTimer] {
		r := registry.New[domain.IdleTimer](name)
		if timer != nil {
			r.Register(registry.Factory[domain.IdleTimer]{
				Name: "fake-" + name,
				New:  func() (domain.IdleTimer, error) { return timer, nil },
			})
		}
		return r
	}
	cmd := session.New(&cli.Env{
		Config:     config.Default(),
		Stdout:     &out,
		Stderr:     &errOut,
		ColorMode:  "never",
		JSONOutput: jsonOut,
		ScreenOff:  reg(domain.DomainScreenOff, screenOff),
		Sleep:      reg(domain.DomainSleep, sleep),
	})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs(append([]string{"idle"}, args...))
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestIdleSetTargetsOneTimer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		args            []string
		ac, battery     int
		wantText        string
		wantSleepTarget bool
	}{
		{name: "both sources", args: []string{"sleep", "set", "30m"}, ac: 1800, battery: 1800, wantText: "sleep: 30m\n", wantSleepTarget: true},
		{name: "never", args: []string{"sleep", "set", "never"}, wantText: "sleep: never\n", wantSleepTarget: true},
		{name: "ac only", args: []string{"sleep", "set", "--ac", "off"}, battery: 60, wantText: "sleep: never plugged in, 1m on battery\n", wantSleepTarget: true},
		{name: "battery only", args: []string{"screen-off", "set", "--battery", "90"}, ac: 120, battery: 90, wantText: "screen-off: 2m plugged in, 1m30s on battery\n"},
		{name: "each source", args: []string{"screen-off", "set", "--ac", "1h", "--battery", "5m"}, ac: 3600, battery: 300, wantText: "screen-off: 1h plugged in, 5m on battery\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			screenOff := &fakeTimer{state: domain.IdleTimeouts{ACSec: 120, BatterySec: 60}}
			sleep := &fakeTimer{state: domain.IdleTimeouts{ACSec: 120, BatterySec: 60}}
			target, other := screenOff, sleep
			if tc.wantSleepTarget {
				target, other = sleep, screenOff
			}
			out, _, err := runIdle(t, screenOff, sleep, false, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if target.state.ACSec != tc.ac || target.state.BatterySec != tc.battery || other.sets != 0 {
				t.Fatalf("target = %+v, other = %+v", target, other)
			}
			if out != tc.wantText {
				t.Fatalf("output = %q, want %q", out, tc.wantText)
			}
		})
	}
}

func TestIdleSetErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args       []string
		wantPrefix string
	}{
		{args: []string{"set"}, wantPrefix: "requires at least "},
		{args: []string{"set", "10m", "--ac", "5m"}, wantPrefix: "invalid argument:"},
		{args: []string{"set", ""}, wantPrefix: "invalid argument "},
		{args: []string{"set", "soon"}, wantPrefix: "invalid argument "},
		{args: []string{"set", "1500ms"}, wantPrefix: "invalid argument "},
		{args: []string{"set", "--", "-5m"}, wantPrefix: "invalid argument "},
		{args: []string{"set", "--battery", "-10"}, wantPrefix: "invalid argument "},
	} {
		timer := &fakeTimer{}
		_, _, err := runIdle(t, timer, timer, false, append([]string{"sleep"}, tc.args...)...)
		if err == nil || !strings.HasPrefix(err.Error(), tc.wantPrefix) {
			t.Errorf("%v: error = %v, want prefix %q", tc.args, err, tc.wantPrefix)
		}
		if timer.sets != 0 {
			t.Errorf("%v: SetTimeouts called on invalid input", tc.args)
		}
	}
}

func TestIdleGetOverview(t *testing.T) {
	t.Parallel()
	screenOff := &fakeTimer{state: domain.IdleTimeouts{Backend: "a", ACSec: 300, BatterySec: 300}}
	sleep := &fakeTimer{state: domain.IdleTimeouts{Backend: "b", BatterySec: 900}}

	out, _, err := runIdle(t, screenOff, sleep, false, "get")
	if want := "screen-off: 5m\nsleep: never plugged in, 15m on battery\n"; err != nil || out != want {
		t.Fatalf("output = %q, %v; want %q", out, err, want)
	}

	// One missing backend must not hide the other timer.
	out, stderr, err := runIdle(t, screenOff, nil, false, "get")
	if err != nil || out != "screen-off: 5m\nsleep: unavailable\n" || !strings.Contains(stderr, "sleep: no backends registered") {
		t.Fatalf("partial output = %q, stderr %q, %v", out, stderr, err)
	}
	out, _, err = runIdle(t, screenOff, nil, true, "get")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ScreenOff *domain.IdleTimeouts `json:"screen_off"`
		Sleep     *domain.IdleTimeouts `json:"sleep"`
		Warnings  []string             `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.ScreenOff == nil || !reflect.DeepEqual(*got.ScreenOff, screenOff.state) || got.Sleep != nil || len(got.Warnings) != 1 {
		t.Fatalf("unexpected JSON: %s", out)
	}

	if _, _, err := runIdle(t, nil, &fakeTimer{err: errors.New("boom")}, false, "get"); err == nil {
		t.Fatal("expected an error when neither timer is readable")
	}
}
