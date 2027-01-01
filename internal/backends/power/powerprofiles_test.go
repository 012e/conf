package power_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/power"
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

func TestPowerProfilesProbe(t *testing.T) {
	t.Parallel()
	t.Run("missing binary", func(t *testing.T) {
		t.Parallel()
		f := power.PowerProfilesFactory(&fakeRunner{})
		if res := f.Probe(); res.OK || res.Kind != registry.KindMissing || res.Tool != "powerprofilesctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("daemon unavailable", func(t *testing.T) {
		t.Parallel()
		f := power.PowerProfilesFactory(&fakeRunner{
			bins: map[string]bool{"powerprofilesctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "", errors.New("dbus error")
			},
		})
		if res := f.Probe(); res.OK || res.Kind != registry.KindUnreachable || res.Tool != "powerprofilesctl" {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("available", func(t *testing.T) {
		t.Parallel()
		f := power.PowerProfilesFactory(&fakeRunner{
			bins: map[string]bool{"powerprofilesctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "balanced\n", nil
			},
		})
		if res := f.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})
}

func TestPowerProfilesStatus(t *testing.T) {
	t.Parallel()
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{
			bins: map[string]bool{"powerprofilesctl": true},
			runFn: func(name string, args ...string) (string, error) {
				if name == "powerprofilesctl" && len(args) == 1 && args[0] == "get" {
					return "balanced\n", nil
				}
				if name == "powerprofilesctl" && len(args) == 1 && args[0] == "list" {
					return "  performance:\n    Driver: platform_profile\n\n* balanced:\n    Driver: platform_profile\n\n  power-saver:\n    Driver: platform_profile\n", nil
				}
				return "", errors.New("unexpected")
			},
		}
		b, err := power.PowerProfilesFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		st, err := b.Status()
		if err != nil {
			t.Fatalf("Status(): %v", err)
		}
		if st.Backend != "powerprofilesctl" || st.Profile != "balanced" {
			t.Fatalf("unexpected status: %+v", st)
		}
		if len(st.Profiles) != 3 || st.Profiles[0] != "performance" || st.Profiles[1] != "balanced" || st.Profiles[2] != "power-saver" {
			t.Fatalf("unexpected profiles: %+v", st.Profiles)
		}
		if len(st.Warnings) != 0 {
			t.Fatalf("expected no warnings, got %+v", st.Warnings)
		}
	})

	t.Run("list error populates warnings", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{
			bins: map[string]bool{"powerprofilesctl": true},
			runFn: func(name string, args ...string) (string, error) {
				if name == "powerprofilesctl" && len(args) == 1 && args[0] == "get" {
					return "balanced\n", nil
				}
				if name == "powerprofilesctl" && len(args) == 1 && args[0] == "list" {
					return "", errors.New("list failed")
				}
				return "", errors.New("unexpected")
			},
		}
		b, err := power.PowerProfilesFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		st, err := b.Status()
		if err != nil {
			t.Fatalf("Status(): %v", err)
		}
		if st.Profile != "balanced" {
			t.Fatalf("unexpected profile: %+v", st)
		}
		if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "list failed") {
			t.Fatalf("expected warning containing 'list failed', got %+v", st.Warnings)
		}
	})

	t.Run("get error", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{
			bins: map[string]bool{"powerprofilesctl": true},
			runFn: func(_ string, _ ...string) (string, error) {
				return "", errors.New("get failed")
			},
		}
		b, err := power.PowerProfilesFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		if _, err := b.Status(); err == nil {
			t.Fatalf("expected error from Status()")
		}
	})
}

func TestPowerProfilesSetProfile(t *testing.T) {
	t.Parallel()
	current := "balanced"
	r := &fakeRunner{
		bins: map[string]bool{"powerprofilesctl": true},
		runFn: func(name string, args ...string) (string, error) {
			if name == "powerprofilesctl" && len(args) == 2 && args[0] == "set" {
				current = args[1]
				return "", nil
			}
			if name == "powerprofilesctl" && len(args) == 1 && args[0] == "get" {
				return current + "\n", nil
			}
			return "", errors.New("unexpected")
		},
	}
	b, err := power.PowerProfilesFactory(r).New()
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	got, err := b.SetProfile(" performance ")
	if err != nil {
		t.Fatalf("SetProfile(): %v", err)
	}
	if got != "performance" {
		t.Fatalf("got %q, want %q", got, "performance")
	}

	rErr := &fakeRunner{
		bins: map[string]bool{"powerprofilesctl": true},
		runFn: func(_ string, _ ...string) (string, error) {
			return "", errors.New("set failed")
		},
	}
	bErr, _ := power.PowerProfilesFactory(rErr).New()
	if _, err := bErr.SetProfile("invalid"); err == nil {
		t.Fatalf("expected error on set failure")
	}

	rGetErr := &fakeRunner{
		bins: map[string]bool{"powerprofilesctl": true},
		runFn: func(_ string, args ...string) (string, error) {
			if args[0] == "set" {
				return "", nil
			}
			return "", errors.New("get failed")
		},
	}
	bGetErr, _ := power.PowerProfilesFactory(rGetErr).New()
	got, err = bGetErr.SetProfile("power-saver")
	if err == nil || got != "power-saver" {
		t.Fatalf("expected requested profile with error, got %q err=%v", got, err)
	}
}
