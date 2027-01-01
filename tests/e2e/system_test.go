//go:build e2e

// Checks against the real system services of the VM.
package e2e

import (
	"slices"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"conf/tests/testkit"
)

func TestSystemServices(t *testing.T) {
	requireSystemVM(t)

	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatalf("connect to the system bus: %v", err)
	}
	defer func() { _ = conn.Close() }()
	for _, name := range []string{
		"org.freedesktop.login1",
		"org.freedesktop.UPower",
		"org.freedesktop.UPower.PowerProfiles",
	} {
		var owned bool
		if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&owned); err != nil {
			t.Fatalf("NameHasOwner(%q): %v", name, err)
		}
		if !owned {
			t.Errorf("%s is not owned on the system bus", name)
		}
	}

	for _, unit := range []string{"pipewire.service", "pipewire-pulse.service", "wireplumber.service"} {
		state := strings.TrimSpace(testkit.MustRunTool(t, "systemctl", "--user", "is-active", unit))
		if state != "active" {
			t.Errorf("systemd user unit %s = %q, want active", unit, state)
		}
	}
}

func TestSystemPowerProfiles(t *testing.T) {
	requireSystemVM(t)
	conf := testkit.ConfBinary(t)
	current := func() string {
		t.Helper()
		return strings.TrimSpace(testkit.MustRunTool(t, "powerprofilesctl", "get"))
	}
	profiles := testkit.MustJSON[[]string](t, testkit.MustRunConf(t, []string{"--json", "power", "profile", "list"}).Stdout)
	got := testkit.MustJSON[map[string]string](t, testkit.MustRunConf(t, []string{"--json", "power", "profile", "get"}).Stdout)
	orig := current()
	if got["profile"] != orig {
		t.Fatalf("conf power profile get = %v, powerprofilesctl says %q", got, orig)
	}
	i := slices.IndexFunc(profiles, func(p string) bool { return p != orig })
	if i < 0 {
		t.Fatalf("power profiles = %v, want one to switch to", profiles)
	}
	// polkit only lets the active session switch profiles, and tests run over SSH.
	t.Cleanup(func() { testkit.MustRunTool(t, "sudo", "powerprofilesctl", "set", orig) })
	testkit.MustRunTool(t, "sudo", conf, "power", "profile", "set", profiles[i])
	if now := current(); now != profiles[i] {
		t.Fatalf("power profile after set = %q, want %q", now, profiles[i])
	}
}

func TestSystemDoctorBackends(t *testing.T) {
	requireSystemVM(t)
	// Not IsolatedConfigOpts, which cuts off the system bus that powerprofilesctl needs.
	env := []testkit.EnvOption{
		testkit.WithEnv("XDG_CONFIG_HOME", t.TempDir()),
		testkit.WithEnv("XDG_STATE_HOME", t.TempDir()),
	}
	for domainName, want := range map[string]string{
		"audio":        "wpctl",
		"power":        "powerprofilesctl",
		"default-apps": "mimeapps",
		"default-dirs": "user-dirs",
	} {
		if got := testkit.SelectedBackend(t, domainName, env...); got != want {
			t.Errorf("doctor %s backend = %q, want %q", domainName, got, want)
		}
	}
}
