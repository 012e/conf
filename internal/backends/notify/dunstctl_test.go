package notify_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/notify"
	"conf/internal/registry"
)

type fakeRunner struct {
	bins  map[string]bool
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	if f.runFn == nil {
		return "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	return f.runFn(name, args...)
}

func TestDunstctlProbe(t *testing.T) {
	t.Parallel()
	t.Run("missing binary", func(t *testing.T) {
		t.Parallel()
		if res := notify.DunstctlFactory(&fakeRunner{}).Probe(); res.OK || res.Kind != registry.KindMissing || res.Tool != "dunstctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("daemon unavailable", func(t *testing.T) {
		t.Parallel()
		f := notify.DunstctlFactory(&fakeRunner{
			bins: map[string]bool{"dunstctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "", errors.New("dbus unavailable")
			},
		})
		if res := f.Probe(); res.OK || res.Kind != registry.KindUnreachable || res.Tool != "dunstctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("available", func(t *testing.T) {
		t.Parallel()
		f := notify.DunstctlFactory(&fakeRunner{
			bins: map[string]bool{"dunstctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "false\n", nil
			},
		})
		if res := f.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})
}

func TestDunstctlStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		out  string
		want bool
	}{
		{"true\n", true},
		{"false\n", false},
	} {
		r := &fakeRunner{
			bins: map[string]bool{"dunstctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return tc.out, nil
			},
		}
		b, err := notify.DunstctlFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		st, err := b.Status()
		if err != nil {
			t.Fatalf("Status(): %v", err)
		}
		if st.Backend != "dunstctl" || st.Paused != tc.want {
			t.Fatalf("Status() = %+v, want paused=%v", st, tc.want)
		}
	}

	rErr := &fakeRunner{
		bins: map[string]bool{"dunstctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			return "", errors.New("failed")
		},
	}
	bErr, _ := notify.DunstctlFactory(rErr).New()
	if _, err := bErr.Status(); err == nil {
		t.Fatalf("expected error from Status()")
	}
}

func TestDunstctlSetPaused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		initial    bool
		mode       string
		wantArg    string
		wantPaused bool
		wantErr    bool
	}{
		{name: "on", initial: false, mode: "on", wantArg: "true", wantPaused: true},
		{name: "pause", initial: false, mode: "pause", wantArg: "true", wantPaused: true},
		{name: "paused", initial: false, mode: "paused", wantArg: "true", wantPaused: true},
		{name: "off", initial: true, mode: "off", wantArg: "false", wantPaused: false},
		{name: "resume", initial: true, mode: "resume", wantArg: "false", wantPaused: false},
		{name: "unpause", initial: true, mode: "unpause", wantArg: "false", wantPaused: false},
		{name: "toggle from false", initial: false, mode: "toggle", wantArg: "toggle", wantPaused: true},
		{name: "toggle from true", initial: true, mode: "toggle", wantArg: "toggle", wantPaused: false},
		{name: "invalid", initial: false, mode: "invalid", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			paused := tc.initial
			var gotArg string
			r := &fakeRunner{
				bins: map[string]bool{"dunstctl": true},
				runFn: func(name string, args ...string) (string, error) {
					if name == "dunstctl" && len(args) == 2 && args[0] == "set-paused" {
						gotArg = args[1]
						switch args[1] {
						case "true":
							paused = true
						case "false":
							paused = false
						case "toggle":
							paused = !paused
						}
						return "", nil
					}
					if name == "dunstctl" && len(args) == 1 && args[0] == "is-paused" {
						if paused {
							return "true\n", nil
						}
						return "false\n", nil
					}
					return "", errors.New("unexpected")
				},
			}
			b, err := notify.DunstctlFactory(r).New()
			if err != nil {
				t.Fatalf("New(): %v", err)
			}
			got, err := b.SetPaused(tc.mode)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for mode %q", tc.mode)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetPaused(%q): %v", tc.mode, err)
			}
			if gotArg != tc.wantArg || got != tc.wantPaused {
				t.Fatalf("SetPaused(%q): arg=%q paused=%v, want arg=%q paused=%v", tc.mode, gotArg, got, tc.wantArg, tc.wantPaused)
			}
		})
	}
}

func TestDunstctlCloseAll(t *testing.T) {
	t.Parallel()
	called := false
	r := &fakeRunner{
		bins: map[string]bool{"dunstctl": true},
		runFn: func(name string, args ...string) (string, error) {
			if name == "dunstctl" && len(args) == 1 && args[0] == "close-all" {
				called = true
				return "", nil
			}
			return "", errors.New("unexpected")
		},
	}
	b, err := notify.DunstctlFactory(r).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	if err := b.CloseAll(); err != nil {
		t.Fatalf("CloseAll(): %v", err)
	}
	if !called {
		t.Fatalf("expected dunstctl close-all to be called")
	}

	rErr := &fakeRunner{
		bins: map[string]bool{"dunstctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			return "", errors.New("close failed")
		},
	}
	bErr, _ := notify.DunstctlFactory(rErr).New()
	if err := bErr.CloseAll(); err == nil {
		t.Fatalf("expected error from CloseAll()")
	}
}
