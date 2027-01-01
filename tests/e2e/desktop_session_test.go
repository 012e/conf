//go:build e2e

package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	requireDesktopSession(t, "", "")
	requireEnv(t, "DBUS_SESSION_BUS_ADDRESS")

	switch de := e2eDE(); de {
	case "gnome":
		for _, svc := range []string{
			"org.gnome.Shell",
			"org.gnome.Mutter.DisplayConfig",
			"org.gnome.SessionManager",
			"org.freedesktop.Notifications",
		} {
			if !dbusNameHasOwner(t, false, svc) {
				t.Fatalf("expected %s to be owned on GNOME session D-Bus", svc)
			}
		}
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			t.Fatalf("connect session bus: %v", err)
		}
		defer func() { _ = conn.Close() }()
		call := conn.Object("org.gnome.Mutter.DisplayConfig", "/org/gnome/Mutter/DisplayConfig").
			Call("org.gnome.Mutter.DisplayConfig.GetCurrentState", 0)
		if call.Err != nil {
			t.Fatalf("Mutter DisplayConfig.GetCurrentState failed: %v", call.Err)
		}
		if len(call.Body) < 2 {
			t.Fatalf("unexpected GetCurrentState reply body length %d", len(call.Body))
		}
	case "kde":
		for _, svc := range []string{
			"org.kde.KWin",
			"org.kde.kded6",
			"org.kde.Solid.PowerManagement",
		} {
			if !dbusNameHasOwner(t, false, svc) {
				t.Fatalf("expected %s to be owned on KDE session D-Bus", svc)
			}
		}
		if isVME2E() {
			requireTool(t, "kscreen-doctor")
			out := testkit.MustRunTool(t, "kscreen-doctor", "-o")
			if !strings.Contains(out, "connected") {
				t.Fatalf("expected at least one connected output from kscreen-doctor -o:\n%s", out)
			}
		}
	default:
		t.Skipf("no compositor check defined for CONF_E2E_DE=%q", de)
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
		if isVME2E() && strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
			t.Fatal("expected Xwayland DISPLAY to be exported under real Wayland desktop session")
		}
	case "x11":
		if strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
			t.Fatal("DISPLAY is not set under X11 session")
		}
		requireTool(t, "xset")
		xsetQ := testkit.MustRunTool(t, "xset", "q")
		if isVME2E() && (!strings.Contains(xsetQ, "DPMS (") || strings.Contains(xsetQ, "Server does not have the DPMS Extension")) {
			t.Fatalf("expected real Xorg DPMS extension in X11 desktop VM:\n%s", xsetQ)
		}
	}
}

func TestDesktopSystemServicesAndAudio(t *testing.T) {
	t.Parallel()
	requireDesktopSession(t, "", "")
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

	// Real power-profiles-daemon without shims; keep real DBUS_SYSTEM_BUS_ADDRESS.
	env := []testkit.EnvOption{
		testkit.WithEnv("XDG_CONFIG_HOME", t.TempDir()),
		testkit.WithEnv("XDG_STATE_HOME", t.TempDir()),
	}
	profs := testkit.MustJSON[[]string](t, testkit.MustRunConf(t, []string{"--json", "power", "profile", "list"}, env...).Stdout)
	if len(profs) == 0 {
		t.Fatalf("expected at least one power profile from live power-profiles-daemon, got empty")
	}
	gotProf := testkit.MustJSON[map[string]string](t, testkit.MustRunConf(t, []string{"--json", "power", "profile", "get"}, env...).Stdout)
	if strings.TrimSpace(gotProf["profile"]) == "" {
		t.Fatalf("expected non-empty active power profile, got %v", gotProf)
	}
}

func TestDesktopDoctorExpectations(t *testing.T) {
	t.Parallel()
	requireDesktopSession(t, "", "")
	if !isVME2E() {
		t.Skip("requires real desktop VM (CONF_E2E_VM=1)")
	}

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

	want := map[string]string{
		"audio":        "wpctl",
		"power":        "powerprofilesctl",
		"default-apps": "mimeapps",
		"default-dirs": "user-dirs",
	}
	switch e2eDE() {
	case "gnome":
		for _, dom := range []string{"background", "cursor", "color-scheme", "screen-off", "sleep", "notify"} {
			want[dom] = "gsettings"
		}
		want["display"] = "mutter"
		if e2eSession() == "x11" {
			want["session"] = "xset"
		}
	case "kde":
		for _, dom := range []string{"background", "cursor", "color-scheme", "notify"} {
			want[dom] = "plasma"
		}
		want["display"] = "kscreen"
		want["session"] = "kscreenlocker"
		want["screen-off"] = "powerdevil"
		want["sleep"] = "powerdevil"
	}

	for dom, wantBackend := range want {
		if got := selected[dom]; got != wantBackend {
			t.Errorf("doctor[%s] selected = %q, want %q (de=%s session=%s)", dom, got, wantBackend, e2eDE(), e2eSession())
		}
	}

	// Each known gap shows up as a skipped subtest, and fails once selection changes so that
	// a new native backend has to be moved into want.
	for dom, gap := range knownBackendGaps(e2eDE(), e2eSession()) {
		t.Run("gap/"+dom, func(t *testing.T) {
			t.Parallel()
			if got := selected[dom]; got != gap {
				t.Fatalf("doctor[%s] selected = %q, known gap expects %q; if a native backend was added, move it from knownBackendGaps to want", dom, got, gap)
			}
			t.Skipf("known gap: no native %s backend for %s/%s (selected %q)", dom, e2eDE(), e2eSession(), gap)
		})
	}
}

// knownBackendGaps maps domains without a native backend to what doctor selects today
// ("" when nothing is usable).
func knownBackendGaps(de, session string) map[string]string {
	if de == "gnome" && session == "wayland" {
		// GNOME has no screensaver apart from screen-off.
		return map[string]string{"session": ""}
	}
	return nil
}

func TestDesktopGSettingsPersistence(t *testing.T) {
	t.Parallel()
	requireDesktopSession(t, "gnome", "")
	requireTool(t, "gsettings")

	const (
		schema = "org.gnome.desktop.interface"
		key    = "clock-show-seconds"
	)

	orig := runGsettings(t, nil, "get", schema, key)
	t.Cleanup(func() {
		cmd := exec.CommandContext(context.WithoutCancel(t.Context()), "gsettings", "set", schema, key, orig)
		_ = cmd.Run()
	})

	next := "true"
	if orig == "true" {
		next = "false"
	}

	runGsettings(t, nil, "set", schema, key, next)
	if got := runGsettings(t, nil, "get", schema, key); got != next {
		t.Fatalf("gsettings %s %s after set = %q, want %q", schema, key, got, next)
	}

	runGsettings(t, nil, "reset", schema, key)
	afterReset := runGsettings(t, nil, "get", schema, key)
	if afterReset != "true" && afterReset != "false" {
		t.Fatalf("gsettings %s %s after reset = %q, want boolean value", schema, key, afterReset)
	}
}
