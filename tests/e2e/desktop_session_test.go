//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"conf/internal/registry"
	"conf/tests/testkit"
)

func dbusNameHasOwner(t *testing.T, systemBus bool, name string) bool {
	t.Helper()
	var (
		conn *dbus.Conn
		err  error
	)
	if systemBus {
		conn, err = dbus.ConnectSystemBus()
	} else {
		conn, err = dbus.ConnectSessionBus()
	}
	if err != nil {
		t.Fatalf("connect dbus (system=%v): %v", systemBus, err)
	}
	defer func() { _ = conn.Close() }()

	var hasOwner bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&hasOwner); err != nil {
		t.Fatalf("NameHasOwner(%q): %v", name, err)
	}
	return hasOwner
}

func dbusUnixSocketPath(addr string) (string, bool) {
	for entry := range strings.SplitSeq(addr, ";") {
		entry = strings.TrimSpace(entry)
		rest, ok := strings.CutPrefix(entry, "unix:")
		if !ok {
			continue
		}
		for kv := range strings.SplitSeq(rest, ",") {
			if p, ok := strings.CutPrefix(kv, "path="); ok && p != "" {
				return p, true
			}
		}
	}
	return "", false
}

func seat0LogindSessionID(t *testing.T) string {
	t.Helper()
	out := testkit.MustRunTool(t, "loginctl", "list-sessions", "--no-legend")
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[3] == "seat0" {
			return fields[0]
		}
	}
	t.Fatalf("no active seat0 logind session found in:\n%s", out)
	return ""
}

func TestDesktopSystemdUserSession(t *testing.T) {
	t.Parallel()
	requireSystemd(t)
	requireTool(t, "systemctl")

	cmd := exec.CommandContext(t.Context(), "systemctl", "--user", "is-system-running")
	out, _ := cmd.CombinedOutput()
	state := strings.TrimSpace(string(out))
	if state != "running" && state != "degraded" {
		t.Fatalf("systemctl --user is-system-running = %q, want \"running\" or \"degraded\"", state)
	}

	busAddr := strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if busAddr == "" {
		t.Fatal("DBUS_SESSION_BUS_ADDRESS is not set under systemd --user session")
	}
	if sockPath, ok := dbusUnixSocketPath(busAddr); ok {
		if _, err := os.Stat(sockPath); err != nil {
			t.Fatalf("DBUS_SESSION_BUS_ADDRESS socket %q does not exist: %v", sockPath, err)
		}
	}

	if isVME2E() {
		requireTool(t, "loginctl")
		sid := seat0LogindSessionID(t)
		props := testkit.MustRunTool(t, "loginctl", "show-session", sid, "-p", "Type", "-p", "Seat", "-p", "Active", "-p", "State")
		kv := make(map[string]string)
		for line := range strings.SplitSeq(props, "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				kv[k] = v
			}
		}
		if kv["Seat"] != "seat0" || kv["Active"] != "yes" || kv["State"] != "active" {
			t.Fatalf("unexpected seat0 session %s properties: %v", sid, kv)
		}
		if wantType := e2eSession(); wantType != "" && kv["Type"] != wantType {
			t.Fatalf("logind session %s Type = %q, want %q", sid, kv["Type"], wantType)
		}
	}
}

func TestDesktopCompositorActive(t *testing.T) {
	t.Parallel()
	spec := requireLiveDesktop(t)
	requireEnv(t, "DBUS_SESSION_BUS_ADDRESS")

	for _, svc := range spec.services {
		if !dbusNameHasOwner(t, false, svc) {
			t.Errorf("expected %s to be owned on the %s session D-Bus", svc, e2eDE())
		}
	}

	switch sess := e2eSession(); sess {
	case "wayland":
		waylandDisplay := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY"))
		if waylandDisplay == "" {
			t.Fatal("WAYLAND_DISPLAY is not set under Wayland session")
		}
		sockPath := waylandDisplay
		if !filepath.IsAbs(sockPath) {
			runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
			if runtimeDir == "" {
				t.Fatal("XDG_RUNTIME_DIR is not set under Wayland session")
			}
			sockPath = filepath.Join(runtimeDir, waylandDisplay)
		}
		if _, err := os.Stat(sockPath); err != nil {
			t.Fatalf("Wayland socket %q does not exist: %v", sockPath, err)
		}
		if strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
			t.Fatal("expected Xwayland DISPLAY to be exported under real Wayland desktop session")
		}
	case "x11":
		if strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
			t.Fatal("DISPLAY is not set under X11 session")
		}
		requireTool(t, "xset")
		xsetQ := testkit.MustRunTool(t, "xset", "q")
		if !strings.Contains(xsetQ, "DPMS (") || strings.Contains(xsetQ, "Server does not have the DPMS Extension") {
			t.Fatalf("expected real Xorg DPMS extension in X11 desktop VM:\n%s", xsetQ)
		}
	}
}

func TestDesktopSystemServices(t *testing.T) {
	t.Parallel()
	if !isVME2E() {
		t.Skip("requires real desktop VM (CONF_E2E_VM=1)")
	}

	for _, svc := range []string{
		"org.freedesktop.login1",
		"org.freedesktop.UPower",
		"org.freedesktop.UPower.PowerProfiles",
	} {
		if !dbusNameHasOwner(t, true, svc) {
			t.Fatalf("expected %s to be owned on system D-Bus", svc)
		}
	}

	for _, unit := range []string{"pipewire.service", "pipewire-pulse.service", "wireplumber.service"} {
		state := strings.TrimSpace(testkit.MustRunTool(t, "systemctl", "--user", "is-active", unit))
		if state != "active" {
			t.Fatalf("systemd user unit %s = %q, want active", unit, state)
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

func TestDesktopDoctorExpectations(t *testing.T) {
	t.Parallel()
	spec := requireLiveDesktop(t)

	// Preserve real desktop session env vars (XDG_CURRENT_DESKTOP, WAYLAND_DISPLAY, DISPLAY, etc.)
	// while isolating conf's config/state dirs so doctor reflects authentic desktop auto-detection.
	env := []testkit.EnvOption{
		testkit.WithEnv("XDG_CONFIG_HOME", t.TempDir()),
		testkit.WithEnv("XDG_STATE_HOME", t.TempDir()),
	}

	report := testkit.MustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, testkit.MustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)

	selected := make(map[string]string, len(report.Domains))
	for _, dr := range report.Domains {
		selected[dr.Domain] = dr.Selected
	}

	for dom, wantBackend := range spec.backends {
		if got, ok := selected[dom]; !ok || got != wantBackend {
			t.Errorf("doctor[%s] selected = %q, want %q (de=%s session=%s)", dom, got, wantBackend, e2eDE(), e2eSession())
		}
	}
}
