package execx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DefaultTimeout bounds external command execution so probes and hotkeys never hang.
const DefaultTimeout = 3 * time.Second

// Runner abstracts command execution for easy unit testing.
type Runner interface {
	Run(name string, args ...string) (string, error)
	LookPath(name string) (string, error)
}

// ContextRunner is an optional interface implemented by Runners that support cancellation.
type ContextRunner interface {
	RunContext(ctx context.Context, name string, args ...string) (string, error)
}

// RunContext delegates to r.RunContext if r implements ContextRunner, or checks ctx.Err()
// and falls back to r.Run otherwise.
func RunContext(ctx context.Context, r Runner, name string, args ...string) (string, error) {
	if cr, ok := r.(ContextRunner); ok {
		return cr.RunContext(ctx, name, args...)
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return r.Run(name, args...)
}

// OSRunner executes commands against the real OS environment.
type OSRunner struct {
	Timeout time.Duration
}

// Default is the shared OSRunner used by production backends.
var Default Runner = OSRunner{Timeout: DefaultTimeout}

// LookPath checks whether an executable exists on PATH.
func (r OSRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

// Run executes a command with a timeout and returns stdout or a descriptive error including stderr.
func (r OSRunner) Run(name string, args ...string) (string, error) {
	return r.RunContext(context.Background(), name, args...)
}

// RunContext executes a command honoring ctx cancellation and r.Timeout (or DefaultTimeout).
func (r OSRunner) RunContext(ctx context.Context, name string, args ...string) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if runErr := runCtx.Err(); runErr != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", fmt.Errorf("command canceled: %s %s: %w", name, strings.Join(args, " "), ctx.Err())
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("command deadline exceeded: %s %s: %w", name, strings.Join(args, " "), ctx.Err())
		}
		if errors.Is(runErr, context.DeadlineExceeded) {
			return "", fmt.Errorf("command timed out after %s: %s %s", timeout, name, strings.Join(args, " "))
		}
		if errors.Is(runErr, context.Canceled) {
			return "", fmt.Errorf("command canceled: %s %s: %w", name, strings.Join(args, " "), runErr)
		}
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

// RunJSON executes a command and unmarshals its stdout into dst.
func RunJSON(r Runner, dst any, name string, args ...string) error {
	out, err := r.Run(name, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), dst); err != nil {
		return fmt.Errorf("parse JSON from %s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// HasCommand returns (true, path) when binary is found on PATH.
func HasCommand(r Runner, name string) (bool, string) {
	p, err := r.LookPath(name)
	if err != nil {
		return false, ""
	}
	return true, p
}
