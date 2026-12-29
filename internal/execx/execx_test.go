package execx_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"conf/internal/execx"
)

type basicRunner struct {
	runFn      func(name string, args ...string) (string, error)
	lookPathFn func(name string) (string, error)
	runCalls   int
}

func (r *basicRunner) Run(name string, args ...string) (string, error) {
	r.runCalls++
	if r.runFn != nil {
		return r.runFn(name, args...)
	}
	return "ok", nil
}

func (r *basicRunner) LookPath(name string) (string, error) {
	if r.lookPathFn != nil {
		return r.lookPathFn(name)
	}
	return "", errors.New("not found")
}

type ctxRunner struct {
	basicRunner
	ctxCalled bool
	gotCtx    context.Context
}

func (r *ctxRunner) RunContext(ctx context.Context, _ string, _ ...string) (string, error) {
	r.ctxCalled = true
	r.gotCtx = ctx
	return "ctx-ok", nil
}

func TestRunContextFallback(t *testing.T) {
	t.Parallel()
	t.Run("delegates to Run when ContextRunner not implemented", func(t *testing.T) {
		t.Parallel()
		r := &basicRunner{
			runFn: func(name string, args ...string) (string, error) {
				return name + ":" + strings.Join(args, ","), nil
			},
		}
		out, err := execx.RunContext(context.Background(), r, "echo", "hi", "there")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "echo:hi,there" {
			t.Fatalf("unexpected output: %q", out)
		}
		if r.runCalls != 1 {
			t.Fatalf("expected 1 Run call, got %d", r.runCalls)
		}
	})

	t.Run("returns ctx error before calling Run", func(t *testing.T) {
		t.Parallel()
		r := &basicRunner{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := execx.RunContext(ctx, r, "echo", "hi")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if r.runCalls != 0 {
			t.Fatalf("expected Run not to be called when ctx canceled, got %d", r.runCalls)
		}
	})

	t.Run("delegates to ContextRunner when implemented", func(t *testing.T) {
		t.Parallel()
		r := &ctxRunner{}
		ctx := t.Context()

		out, err := execx.RunContext(ctx, r, "echo", "hi")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ctx-ok" {
			t.Fatalf("unexpected output: %q", out)
		}
		if !r.ctxCalled {
			t.Fatalf("expected RunContext to be called")
		}
		if r.gotCtx != ctx {
			t.Fatalf("expected original ctx to be passed")
		}
		if r.runCalls != 0 {
			t.Fatalf("expected Run not to be called, got %d", r.runCalls)
		}
	})
}

func TestOSRunnerRunContextCancellation(t *testing.T) {
	t.Parallel()
	r := execx.OSRunner{Timeout: 5 * time.Second}

	t.Run("pre-canceled context", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := r.RunContext(ctx, "sleep", "5")
		if err == nil {
			t.Fatalf("expected cancellation error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("expected canceled message, got %q", err.Error())
		}
	})

	t.Run("canceled while running", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		_, err := r.RunContext(ctx, "sleep", "5")
		if err == nil {
			t.Fatalf("expected cancellation error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("expected canceled message, got %q", err.Error())
		}
	})

	t.Run("caller deadline exceeded", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		_, err := r.RunContext(ctx, "sleep", "5")
		if err == nil {
			t.Fatalf("expected deadline exceeded error")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if !strings.Contains(err.Error(), "deadline exceeded") {
			t.Fatalf("expected deadline exceeded message, got %q", err.Error())
		}
	})

	t.Run("runner timeout", func(t *testing.T) {
		t.Parallel()
		short := execx.OSRunner{Timeout: 50 * time.Millisecond}
		_, err := short.RunContext(context.Background(), "sleep", "5")
		if err == nil {
			t.Fatalf("expected timeout error")
		}
		if !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected timeout message, got %q", err.Error())
		}
	})
}

func TestHasCommand(t *testing.T) {
	t.Parallel()
	r := &basicRunner{
		lookPathFn: func(name string) (string, error) {
			if name == "wpctl" {
				return "/usr/bin/wpctl", nil
			}
			return "", errors.New("executable file not found")
		},
	}

	ok, path := execx.HasCommand(r, "wpctl")
	if !ok || path != "/usr/bin/wpctl" {
		t.Fatalf("expected (true, /usr/bin/wpctl), got (%v, %q)", ok, path)
	}

	ok, path = execx.HasCommand(r, "missing")
	if ok || path != "" {
		t.Fatalf("expected (false, \"\"), got (%v, %q)", ok, path)
	}
}
