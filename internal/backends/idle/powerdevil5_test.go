package idle_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/registry"
)

// powerdevil5Fake emulates the KF5 KConfig tools and PowerDevil 5 on D-Bus.
type powerdevil5Fake struct {
	store     map[string]string // "profile/group/key"
	stopped   bool
	reloads   int
	reloadErr error
	writes    []string
}

func (f *powerdevil5Fake) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }

func (f *powerdevil5Fake) Run(name string, args ...string) (string, error) {
	if name == "busctl" {
		if slices.Contains(args, "NameHasOwner") {
			return fmt.Sprintf(`{"type":"b","data":[%t]}`, !f.stopped), nil
		}
		if args[len(args)-1] != "refreshStatus" {
			return "", fmt.Errorf("unexpected busctl call: %v", args)
		}
		f.reloads++
		return "", f.reloadErr
	}
	if len(args) < 8 || args[1] != "powermanagementprofilesrc" {
		return "", fmt.Errorf("unexpected command: %s %v", name, args)
	}
	key := args[3] + "/" + args[5] + "/" + args[7]
	switch name {
	case "kreadconfig5":
		if v, ok := f.store[key]; ok {
			return v + "\n", nil
		}
		return args[len(args)-1] + "\n", nil
	case "kwriteconfig5":
		if args[len(args)-1] == "--delete" {
			f.writes = append(f.writes, "-"+key)
			delete(f.store, key)
			return "", nil
		}
		f.writes = append(f.writes, key+"="+args[len(args)-1])
		f.store[key] = args[len(args)-1]
		return "", nil
	}
	return "", fmt.Errorf("unexpected command: %s %v", name, args)
}

func powerdevil5Env() func(string) string {
	return envOf("XDG_CURRENT_DESKTOP", "KDE", "KDE_SESSION_VERSION", "5")
}

func TestPowerdevil5Probe(t *testing.T) {
	t.Parallel()
	if res := idle.PowerdevilSleepFactoryWithEnv(&powerdevil5Fake{}, powerdevil5Env()).Probe(); !res.OK {
		t.Errorf("probe = %+v", res)
	}
	res := idle.PowerdevilSleepFactoryWithEnv(&powerdevil5Fake{stopped: true}, powerdevil5Env()).Probe()
	if res.Kind != registry.KindUnreachable {
		t.Errorf("probe without PowerDevil = %+v", res)
	}
}

func TestPowerdevil5ScreenOff(t *testing.T) {
	t.Parallel()
	f := &powerdevil5Fake{store: map[string]string{"AC/DPMSControl/idleTime": "600"}}
	b := mustNew(t, idle.PowerdevilScreenOffFactoryWithEnv(f, powerdevil5Env()))
	// A missing group means the action is off.
	st, err := b.Status()
	assertTimeouts(t, st, err, 600, 0)

	st, err = b.SetTimeouts(domain.IdleTimeoutUpdate{ACSec: new(0), BatterySec: new(90)})
	assertTimeouts(t, st, err, 0, 90)
	want := []string{"-AC/DPMSControl/idleTime", "-AC/DPMSControl/lockBeforeTurnOff", "Battery/DPMSControl/idleTime=90"}
	if !slices.Equal(f.writes, want) || f.reloads != 1 {
		t.Errorf("writes = %q (reloads %d), want %q", f.writes, f.reloads, want)
	}
}

func TestPowerdevil5Sleep(t *testing.T) {
	t.Parallel()
	f := &powerdevil5Fake{store: map[string]string{
		"AC/SuspendSession/idleTime": "900000", "AC/SuspendSession/suspendType": "2",
		// Shutting down when idle is not sleeping.
		"Battery/SuspendSession/idleTime": "600000", "Battery/SuspendSession/suspendType": "8",
	}}
	b := mustNew(t, idle.PowerdevilSleepFactoryWithEnv(f, powerdevil5Env()))
	st, err := b.Status()
	assertTimeouts(t, st, err, 900, 0)

	// Hibernate is kept, and any other action becomes suspend.
	st, err = b.SetTimeouts(both(60))
	assertTimeouts(t, st, err, 60, 60)
	want := []string{
		"AC/SuspendSession/idleTime=60000", "AC/SuspendSession/suspendType=2",
		"Battery/SuspendSession/idleTime=60000", "Battery/SuspendSession/suspendType=1",
	}
	if !slices.Equal(f.writes, want) {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}

	st, err = b.SetTimeouts(both(0))
	assertTimeouts(t, st, err, 0, 0)
	if len(f.store) != 0 {
		t.Errorf("keys left after disabling: %v", f.store)
	}
}

func TestPowerdevil5Rejects(t *testing.T) {
	t.Parallel()
	f := &powerdevil5Fake{store: map[string]string{}}
	b := mustNew(t, idle.PowerdevilSleepFactoryWithEnv(f, powerdevil5Env()))
	for _, sec := range []int{5, 3_000_000} {
		if _, err := b.SetTimeouts(both(sec)); err == nil || !strings.Contains(err.Error(), "invalid argument") {
			t.Errorf("SetTimeouts(%d) err = %v", sec, err)
		}
	}
	if len(f.writes) != 0 {
		t.Errorf("rejected input wrote %q", f.writes)
	}
	f.reloadErr = errors.New("no reply")
	if _, err := b.SetTimeouts(both(60)); err == nil || !strings.Contains(err.Error(), "did not reload") {
		t.Errorf("reload failure: err = %v", err)
	}
}
