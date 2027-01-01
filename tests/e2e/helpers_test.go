//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"conf/tests/testkit"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testkit.Cleanup()
	os.Exit(code)
}

var (
	audioDaemonMu sync.Mutex   // serializes tests mutating shared PulseAudio/PipeWire/ALSA
	xvfbDisplayMu sync.RWMutex // coordinates Xvfb XRandR readers vs mutators
	xvfbRootMu    sync.Mutex   // serializes tests mutating shared Xvfb root window pixmap
)

func lockResource(t *testing.T, mu *sync.Mutex) {
	t.Helper()
	mu.Lock()
	t.Cleanup(mu.Unlock)
}

func lockShared(t *testing.T, mu *sync.RWMutex) {
	t.Helper()
	mu.RLock()
	t.Cleanup(mu.RUnlock)
}

func lockExclusive(t *testing.T, mu *sync.RWMutex) {
	t.Helper()
	mu.Lock()
	t.Cleanup(mu.Unlock)
}

func requireOrSkip(t *testing.T, cond bool, format string, args ...any) {
	t.Helper()
	if cond {
		return
	}
	if os.Getenv("CONF_E2E_STRICT") == "1" {
		t.Fatalf(format+" (CONF_E2E_STRICT=1)", args...)
	}
	t.Skipf(format, args...)
}

func requireEnv(t *testing.T, key string) string {
	t.Helper()
	v := strings.TrimSpace(os.Getenv(key))
	requireOrSkip(t, v != "", "%s is not set", key)
	return v
}

func requireTool(t *testing.T, name string) {
	t.Helper()
	_, err := exec.LookPath(name)
	requireOrSkip(t, err == nil, "%s not found in PATH", name)
}

func e2eDE() string {
	return strings.TrimSpace(os.Getenv("CONF_E2E_DE"))
}

func e2eSession() string {
	return strings.TrimSpace(os.Getenv("CONF_E2E_SESSION"))
}

func isSystemdE2E() bool {
	return strings.TrimSpace(os.Getenv("CONF_E2E_SYSTEMD")) == "1"
}

func isVME2E() bool {
	return strings.TrimSpace(os.Getenv("CONF_E2E_VM")) == "1"
}

// skipInVM keeps tests that do not depend on the desktop out of the desktop VMs.
func skipInVM(t *testing.T) {
	t.Helper()
	if isVME2E() {
		t.Skip("covered by the Docker job")
	}
}

func isSystemVM() bool {
	return strings.TrimSpace(os.Getenv("CONF_E2E_SYSTEM")) == "1"
}

// requireSystemVM is for tests of system services that run on one VM only.
func requireSystemVM(t *testing.T) {
	t.Helper()
	if !isVME2E() || !isSystemVM() {
		t.Skip("requires the system VM (CONF_E2E_SYSTEM=1)")
	}
}

// skipInVMExceptSystem is for tests that need more than the Docker job offers.
func skipInVMExceptSystem(t *testing.T) {
	t.Helper()
	if !isSystemVM() {
		skipInVM(t)
	}
}

func requireSystemd(t *testing.T) {
	t.Helper()
	if !isSystemdE2E() {
		t.Skip("requires systemd --user E2E environment (CONF_E2E_SYSTEMD=1)")
	}
}

// requireX11Display needs any reachable X server, including Xwayland.
func requireX11Display(t *testing.T) {
	t.Helper()
	requireEnv(t, "DISPLAY")
}

// requireX11Session needs a native X11 session: xrandr and xset backends reject Wayland,
// where DISPLAY only points at Xwayland.
func requireX11Session(t *testing.T) {
	t.Helper()
	if e2eSession() == "wayland" {
		t.Skip("requires a native X11 session; running under wayland")
	}
	requireX11Display(t)
}
