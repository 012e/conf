package testkit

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
	"time"

	"conf/internal/backends/backlight"
	"conf/internal/backends/battery"
	"conf/internal/registry"
)

// DefaultCmdTimeout bounds external tool and conf binary invocations.
const DefaultCmdTimeout = 30 * time.Second

const (
	defaultPollInterval = 20 * time.Millisecond
	envPathPrefix       = "PATH="
)

var (
	buildOnce sync.Once
	builtDir  string
	builtBin  string
	buildErr  error
)

// Cleanup removes the temporary directory holding the compiled conf binary, if created.
// Safe to call from TestMain.
func Cleanup() {
	if builtDir != "" {
		_ = os.RemoveAll(builtDir)
	}
}

func repoRoot(tb testing.TB) string {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// ConfBinary returns the prebuilt CONF_BIN if set, otherwise builds conf once for the test run.
func ConfBinary(tb testing.TB) string {
	tb.Helper()
	if env := strings.TrimSpace(os.Getenv("CONF_BIN")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		tb.Fatalf("CONF_BIN=%q does not exist", env)
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "conf-test-bin-*") //nolint:usetesting // temp dir holds built binary shared across tests via buildOnce
		if err != nil {
			buildErr = err
			return
		}
		builtDir = dir
		bin := filepath.Join(dir, "conf")
		ctx, cancel := context.WithTimeout(context.WithoutCancel(tb.Context()), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
		cmd.Dir = repoRoot(tb)
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = errors.New(string(out) + ": " + err.Error())
			return
		}
		builtBin = bin
	})
	if buildErr != nil {
		tb.Fatalf("build conf binary: %v", buildErr)
	}
	return builtBin
}

// CmdResult captures the exit code and output streams of a conf invocation.
type CmdResult struct {
	Code   int
	Stdout string
	Stderr string
}

// EnvOption mutates a process environment slice.
type EnvOption func([]string) []string

// DBusEnv sets DBUS_SYSTEM_BUS_ADDRESS to addr.
func DBusEnv(addr string) EnvOption {
	return WithEnv("DBUS_SYSTEM_BUS_ADDRESS", addr)
}

// WithEnv replaces or appends k=v in the environment slice.
func WithEnv(k, v string) EnvOption {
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

// WithoutEnv removes the named environment variables.
func WithoutEnv(keys ...string) EnvOption {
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

// WithoutEnvPrefix removes all environment variables matching any given prefix.
func WithoutEnvPrefix(prefixes ...string) EnvOption {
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

// WithPrependedPath prepends dir to PATH.
func WithPrependedPath(dir string) EnvOption {
	return func(env []string) []string {
		cur := ""
		for _, entry := range env {
			if v, ok := strings.CutPrefix(entry, envPathPrefix); ok {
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
		return WithEnv("PATH", next)(env)
	}
}

// ExtendEnv returns a new slice containing base followed by extra without aliasing base.
func ExtendEnv(base []EnvOption, extra ...EnvOption) []EnvOption {
	out := make([]EnvOption, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// IsolatedConfigOpts returns isolated XDG config/state/autorandr dirs and disables
// host system D-Bus and ambient CONF_* / desktop overrides.
func IsolatedConfigOpts(tb testing.TB) (xdgConfig string, opts []EnvOption) {
	tb.Helper()
	xdgConfig = tb.TempDir()
	xdgState := tb.TempDir()
	profileDir := filepath.Join(tb.TempDir(), "autorandr")
	opts = []EnvOption{
		WithEnv("XDG_CONFIG_HOME", xdgConfig),
		WithEnv("XDG_STATE_HOME", xdgState),
		WithEnv("AUTORANDR_PROFILE_FOLDER", profileDir),
		WithEnv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent"),
		WithoutEnvPrefix("CONF_"),
		WithoutEnv(
			backlight.EnvBacklightSysfsDir,
			battery.EnvBatterySysfsDir,
			"XDG_CURRENT_DESKTOP",
			"GSETTINGS_BACKEND",
		),
	}
	return xdgConfig, opts
}

// RunConf executes the compiled conf binary with args and optional env overrides.
func RunConf(tb testing.TB, args []string, opts ...EnvOption) CmdResult {
	tb.Helper()
	bin := ConfBinary(tb)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tb.Context()), DefaultCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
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
			tb.Fatalf("exec %s %v: %v", bin, args, err)
		}
	}
	return CmdResult{
		Code:   code,
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}
}

// MustRunConf executes conf and fails the test if the exit code is non-zero.
func MustRunConf(tb testing.TB, args []string, opts ...EnvOption) CmdResult {
	tb.Helper()
	res := RunConf(tb, args, opts...)
	if res.Code != 0 {
		tb.Fatalf("conf %v failed (exit %d)\nstdout: %s\nstderr: %s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res
}

// MustJSON unmarshals raw JSON into T or fails the test.
func MustJSON[T any](tb testing.TB, raw string) T {
	tb.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		tb.Fatalf("decode JSON failed: %v\nraw: %s", err, raw)
	}
	return v
}

// MustRunTool runs an external tool bounded by DefaultCmdTimeout and fails on error.
func MustRunTool(tb testing.TB, name string, args ...string) string {
	tb.Helper()
	// Cleanups run tools too, after tb.Context is canceled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tb.Context()), DefaultCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tb.Fatalf("%s %v failed: %v\noutput: %s", name, args, err, string(out))
	}
	return string(out)
}

// AssertCleanJSONError verifies exit code, empty stdout, and optional stderr substring.
func AssertCleanJSONError(tb testing.TB, res CmdResult, wantCode int, wantStderrSubstr string) {
	tb.Helper()
	if res.Code != wantCode {
		tb.Errorf("exit code = %d, want %d\nstdout: %s\nstderr: %s", res.Code, wantCode, res.Stdout, res.Stderr)
	}
	if strings.TrimSpace(res.Stdout) != "" {
		tb.Errorf("expected empty stdout in JSON error mode, got %q", res.Stdout)
	}
	if wantStderrSubstr != "" && !strings.Contains(res.Stderr, wantStderrSubstr) {
		tb.Errorf("stderr = %q, want substring %q", res.Stderr, wantStderrSubstr)
	}
}

// DoctorDomains invokes `conf --json doctor [extraArgs...]` and returns all DomainReports.
func DoctorDomains(tb testing.TB, extraArgs []string, opts ...EnvOption) []registry.DomainReport {
	tb.Helper()
	args := make([]string, 0, 2+len(extraArgs))
	args = append(args, "--json", "doctor")
	args = append(args, extraArgs...)
	rep := MustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](tb, MustRunConf(tb, args, opts...).Stdout)
	return rep.Domains
}

// SelectedBackend returns the selected backend name for domainName from `conf --json doctor`.
func SelectedBackend(tb testing.TB, domainName string, opts ...EnvOption) string {
	tb.Helper()
	for _, dr := range DoctorDomains(tb, nil, opts...) {
		if dr.Domain == domainName {
			return dr.Selected
		}
	}
	tb.Fatalf("domain %q not found in doctor report", domainName)
	return ""
}

// WaitForCondition polls pred until it returns true or timeout elapses.
func WaitForCondition(tb testing.TB, desc string, timeout time.Duration, pred func() bool) {
	tb.Helper()
	if timeout <= 0 {
		timeout = DefaultTUITimeout
	}
	deadline := time.Now().Add(timeout)
	for {
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			tb.Fatalf("timed out after %s waiting for %s", timeout, desc)
		}
		time.Sleep(defaultPollInterval)
	}
}
