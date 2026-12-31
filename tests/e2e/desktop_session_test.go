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
)

func dbusNameHasOwner(t *testing.T, name string) bool {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatalf("connect session dbus: %v", err)
	}
	defer func() { _ = conn.Close() }()

	var hasOwner bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&hasOwner); err != nil {
		t.Fatalf("NameHasOwner(%q): %v", name, err)
	}
	return hasOwner
}

func dbusUnixSocketPath(addr string) (string, bool) {
	for _, entry := range strings.Split(addr, ";") {
		entry = strings.TrimSpace(entry)
		rest, ok := strings.CutPrefix(entry, "unix:")
		if !ok {
			continue
		}
		for _, kv := range strings.Split(rest, ",") {
			if p, ok := strings.CutPrefix(kv, "path="); ok && p != "" {
				return p, true
			}
		}
	}
	return "", false
}

func TestDesktopSystemdUserSession(t *testing.T) {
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
}

func TestDesktopCompositorActive(t *testing.T) {
	requireDesktopSession(t, "", "")
	requireEnv(t, "DBUS_SESSION_BUS_ADDRESS")

	switch de := e2eDE(); de {
	case "gnome":
		hasShell := dbusNameHasOwner(t, "org.gnome.Shell")
		hasMutter := dbusNameHasOwner(t, "org.gnome.Mutter.DisplayConfig")
		if !hasShell && !hasMutter {
			t.Fatal("expected org.gnome.Shell or org.gnome.Mutter.DisplayConfig to be owned on session D-Bus")
		}
	case "kde":
		if !dbusNameHasOwner(t, "org.kde.KWin") {
			t.Fatal("expected org.kde.KWin to be owned on session D-Bus")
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
	case "x11":
		if strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
			t.Fatal("DISPLAY is not set under X11 session")
		}
		requireTool(t, "xset")
		mustRunTool(t, "xset", "q")
	}
}

func TestDesktopGSettingsPersistence(t *testing.T) {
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
