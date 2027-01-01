//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"sync"
	"testing"

	"conf/tests/testkit"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testkit.Cleanup()
	os.Exit(code)
}

var audioDaemonMu sync.Mutex // serializes tests mutating shared PulseAudio/PipeWire/ALSA

func lockResource(t *testing.T, mu *sync.Mutex) {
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

func requireTool(t *testing.T, name string) {
	t.Helper()
	_, err := exec.LookPath(name)
	requireOrSkip(t, err == nil, "%s not found in PATH", name)
}

func isVME2E() bool {
	return os.Getenv("CONF_E2E_VM") == "1"
}

// skipInVM keeps the tests that the Docker job covers out of the system VM.
func skipInVM(t *testing.T) {
	t.Helper()
	if isVME2E() {
		t.Skip("covered by the Docker job")
	}
}

// requireSystemVM is for tests of system services, which need the VM.
func requireSystemVM(t *testing.T) {
	t.Helper()
	if !isVME2E() {
		t.Skip("requires the system VM (CONF_E2E_VM=1)")
	}
}
