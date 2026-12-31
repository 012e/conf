//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"conf/internal/backends/backlight"
	"conf/internal/backends/battery"
)

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error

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

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// confBinary returns the prebuilt CONF_BIN if set, otherwise builds conf once for the test run.
func confBinary(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("CONF_BIN")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		t.Fatalf("CONF_BIN=%q does not exist", env)
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "conf-e2e-bin-*") //nolint:usetesting // temp dir holds built binary shared across all tests via buildOnce
		if err != nil {
			buildErr = err
			return
		}
		bin := filepath.Join(dir, "conf")
		cmd := exec.CommandContext(context.WithoutCancel(t.Context()), "go", "build", "-o", bin, ".")
		cmd.Dir = repoRoot(t)
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = errors.New(string(out) + ": " + err.Error())
			return
		}
		builtBin = bin
	})
	if buildErr != nil {
		t.Fatalf("build conf binary: %v", buildErr)
	}
	return builtBin
}

type cmdResult struct {
	Code   int
	Stdout string
	Stderr string
}

type envOption func([]string) []string

func dbusEnv(addr string) envOption {
	return withEnv("DBUS_SYSTEM_BUS_ADDRESS", addr)
}

func withEnv(k, v string) envOption {
	return func(env []string) []string {
		prefix := k + "="
		out := make([]string, 0, len(env)+1)
		for _, entry := range env {
			if !strings.HasPrefix(entry, prefix) {
				out = append(out, entry)
			}
		}
		return append(out, prefix+v)
	}
}

func withoutEnv(keys ...string) envOption {
	return func(env []string) []string {
		drop := make(map[string]bool, len(keys))
		for _, k := range keys {
			drop[k] = true
		}
		out := make([]string, 0, len(env))
		for _, entry := range env {
			k, _, _ := strings.Cut(entry, "=")
			if !drop[k] {
				out = append(out, entry)
			}
		}
		return out
	}
}

func withoutEnvPrefix(prefixes ...string) envOption {
	return func(env []string) []string {
		out := make([]string, 0, len(env))
		for _, entry := range env {
			k, _, _ := strings.Cut(entry, "=")
			drop := false
			for _, p := range prefixes {
				if strings.HasPrefix(k, p) {
					drop = true
					break
				}
			}
			if !drop {
				out = append(out, entry)
			}
		}
		return out
	}
}

// runConf executes the compiled conf binary with args and optional env overrides.
func runConf(t *testing.T, args []string, opts ...envOption) cmdResult {
	t.Helper()
	bin := confBinary(t)
	cmd := exec.CommandContext(context.WithoutCancel(t.Context()), bin, args...)
	env := os.Environ()
	for _, opt := range opts {
		env = opt(env)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("exec %s %v: %v", bin, args, err)
		}
	}
	return cmdResult{
		Code:   code,
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}
}

func mustRunConf(t *testing.T, args []string, opts ...envOption) cmdResult {
	t.Helper()
	res := runConf(t, args, opts...)
	if res.Code != 0 {
		t.Fatalf("conf %v failed (exit %d)\nstdout: %s\nstderr: %s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res
}

func mustJSON[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("decode JSON failed: %v\nraw: %s", err, raw)
	}
	return v
}

func mustRunTool(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\noutput: %s", name, args, err, string(out))
	}
	return string(out)
}

func requireEnv(t *testing.T, key string) string {
	t.Helper()
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		if os.Getenv("CONF_E2E_STRICT") == "1" {
			t.Fatalf("%s is not set (CONF_E2E_STRICT=1)", key)
		}
		t.Skipf("%s is not set", key)
	}
	return v
}

func requireTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		if os.Getenv("CONF_E2E_STRICT") == "1" {
			t.Fatalf("%s not found in PATH (CONF_E2E_STRICT=1)", name)
		}
		t.Skipf("%s not found in PATH", name)
	}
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

func requireDesktopSession(t *testing.T, de, session string) {
	t.Helper()
	gotDE := e2eDE()
	gotSession := e2eSession()
	if de != "" && gotDE != de {
		t.Skipf("requires CONF_E2E_DE=%q (got %q)", de, gotDE)
	}
	if session != "" && gotSession != session {
		t.Skipf("requires CONF_E2E_SESSION=%q (got %q)", session, gotSession)
	}
	if de == "" && session == "" && (gotDE == "" || gotDE == "minimal") {
		t.Skipf("requires a desktop environment session (CONF_E2E_DE=%q)", gotDE)
	}
}

func requireSystemd(t *testing.T) {
	t.Helper()
	if !isSystemdE2E() {
		t.Skip("requires systemd --user E2E environment (CONF_E2E_SYSTEMD=1)")
	}
}

func requireX11Display(t *testing.T) {
	t.Helper()
	if e2eSession() == "wayland" {
		t.Skip("requires native X11 session; running under wayland")
	}
	requireEnv(t, "DISPLAY")
}

func requireDunstSession(t *testing.T) {
	t.Helper()
	if de := e2eDE(); de == "gnome" || de == "kde" {
		t.Skipf("requires standalone dunst notification daemon; %s manages org.freedesktop.Notifications", de)
	}
}

func writeShim(t *testing.T, dir, name, script string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write shim %s: %v", p, err)
	}
	return p
}

func withPrependedPath(dir string) envOption {
	return func(env []string) []string {
		cur := ""
		for _, entry := range env {
			if v, ok := strings.CutPrefix(entry, "PATH="); ok {
				cur = v
				break
			}
		}
		if cur == "" {
			cur = os.Getenv("PATH")
		}
		next := dir
		if cur != "" {
			next = dir + string(os.PathListSeparator) + cur
		}
		return withEnv("PATH", next)(env)
	}
}

func assertCleanJSONError(t *testing.T, res cmdResult, wantCode int, wantStderrSubstr string) {
	t.Helper()
	if res.Code != wantCode {
		t.Errorf("exit code = %d, want %d\nstdout: %s\nstderr: %s", res.Code, wantCode, res.Stdout, res.Stderr)
	}
	if strings.TrimSpace(res.Stdout) != "" {
		t.Errorf("expected empty stdout in JSON error mode, got %q", res.Stdout)
	}
	if wantStderrSubstr != "" && !strings.Contains(res.Stderr, wantStderrSubstr) {
		t.Errorf("stderr = %q, want substring %q", res.Stderr, wantStderrSubstr)
	}
}

func isolatedConfigOpts(t *testing.T) (xdgConfig string, opts []envOption) {
	t.Helper()
	xdgConfig = t.TempDir()
	xdgState := t.TempDir()
	profileDir := filepath.Join(t.TempDir(), "autorandr")
	opts = []envOption{
		withEnv("XDG_CONFIG_HOME", xdgConfig),
		withEnv("XDG_STATE_HOME", xdgState),
		withEnv("AUTORANDR_PROFILE_FOLDER", profileDir),
		withoutEnvPrefix("CONF_"),
		withoutEnv(
			backlight.EnvBacklightSysfsDir,
			battery.EnvBatterySysfsDir,
			"XDG_CURRENT_DESKTOP",
			"GSETTINGS_BACKEND",
		),
	}
	return xdgConfig, opts
}
