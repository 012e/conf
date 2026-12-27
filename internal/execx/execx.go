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

// Run executes a command with a timeout and returns trimmed stdout or a descriptive error including stderr.
func (r OSRunner) Run(name string, args ...string) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("command timed out after %s: %s %s", timeout, name, strings.Join(args, " "))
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
