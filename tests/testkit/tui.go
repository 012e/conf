package testkit

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

// Default PTY dimensions and timing constants for TUI tests.
const (
	DefaultTUICols    = 120
	DefaultTUIRows    = 36
	DefaultTUITimeout = 5 * time.Second
	TUIPollInterval   = 20 * time.Millisecond
)

type tuiConfig struct {
	cols int
	rows int
	env  []EnvOption
}

// TUIOption configures a TUISession started by StartTUI.
type TUIOption func(*tuiConfig)

// WithTUISize sets the initial PTY columns and rows.
func WithTUISize(cols, rows int) TUIOption {
	return func(c *tuiConfig) {
		c.cols = cols
		c.rows = rows
	}
}

// WithTUIEnv appends environment options to the TUI process.
func WithTUIEnv(opts ...EnvOption) TUIOption {
	return func(c *tuiConfig) {
		c.env = append(c.env, opts...)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (lw lockedWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.w.Write(p)
}

// TUISession runs the compiled conf binary inside a real PTY connected to a
// concurrency-safe vt10x virtual terminal emulator.
type TUISession struct {
	tb      testing.TB
	cmd     *exec.Cmd
	ptmx    *os.File
	writeMu sync.Mutex
	vt      vt10x.Terminal

	outDone chan struct{}
	waitCh  chan struct{}

	mu       sync.Mutex
	exited   bool
	exitCode int
	exitErr  error

	closeOnce sync.Once
}

// StartTUI spawns conf with args inside a real PTY attached to a vt10x terminal.
func StartTUI(tb testing.TB, args []string, opts ...TUIOption) *TUISession {
	tb.Helper()

	cfg := tuiConfig{
		cols: DefaultTUICols,
		rows: DefaultTUIRows,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	bin := ConfBinary(tb)
	cmd := exec.CommandContext(tb.Context(), bin, args...)

	env := os.Environ()
	defaultEnv := []EnvOption{
		WithEnv("TERM", "xterm-256color"),
		WithEnv("COLORTERM", "truecolor"),
		WithEnv("COLORFGBG", "15;0"),
	}
	for _, opt := range defaultEnv {
		env = opt(env)
	}
	for _, opt := range cfg.env {
		env = opt(env)
	}
	cmd.Env = env

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: uint16(cfg.cols),
		Rows: uint16(cfg.rows),
	})
	if err != nil {
		tb.Fatalf("start PTY for conf %v: %v", args, err)
	}

	s := &TUISession{
		tb:      tb,
		cmd:     cmd,
		ptmx:    ptmx,
		outDone: make(chan struct{}),
		waitCh:  make(chan struct{}),
	}
	lw := lockedWriter{mu: &s.writeMu, w: ptmx}
	s.vt = vt10x.New(vt10x.WithSize(cfg.cols, cfg.rows), vt10x.WithWriter(lw))

	// Use vt.Parse(br) rather than io.Copy(vt, ptmx): vt10x.Write returns a
	// short write without error when a multi-byte UTF-8 rune splits across reads.
	go func() {
		defer close(s.outDone)
		br := bufio.NewReaderSize(s.ptmx, 4096)
		for {
			if err := s.vt.Parse(br); err != nil {
				return
			}
		}
	}()

	go func() {
		waitErr := s.cmd.Wait()
		code := 0
		if waitErr != nil {
			if exitErr, ok := errors.AsType[*exec.ExitError](waitErr); ok {
				code = exitErr.ExitCode()
			} else {
				code = -1
			}
		}
		s.mu.Lock()
		s.exited = true
		s.exitCode = code
		s.exitErr = waitErr
		s.mu.Unlock()
		close(s.waitCh)
	}()

	tb.Cleanup(s.Close)
	return s
}

// Close terminates the TUI process if still running and closes the PTY.
func (s *TUISession) Close() {
	s.closeOnce.Do(func() {
		if !s.isExited() && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = s.ptmx.Close()

		waitChanWithTimeout(s.outDone, 500*time.Millisecond)
		select {
		case <-s.waitCh:
		case <-time.After(500 * time.Millisecond):
		}
	})
}

func waitChanWithTimeout(ch <-chan struct{}, d time.Duration) {
	select {
	case <-ch:
	case <-time.After(d):
	}
}

func (s *TUISession) isExited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited
}

func (s *TUISession) exitStatus() (exited bool, code int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited, s.exitCode, s.exitErr
}

// Screen returns the current rendered terminal screen as plain text.
func (s *TUISession) Screen() string {
	s.vt.Lock()
	cols, rows := s.vt.Size()
	lines := make([]string, rows)
	var b strings.Builder
	for y := range rows {
		b.Reset()
		for x := range cols {
			ch := s.vt.Cell(x, y).Char
			if ch == 0 {
				ch = ' '
			}
			b.WriteRune(ch)
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	s.vt.Unlock()
	return strings.Join(lines, "\n")
}

// Lines returns the current rendered screen split into lines.
func (s *TUISession) Lines() []string {
	return strings.Split(s.Screen(), "\n")
}

// FindText locates the first occurrence of substr on the rendered screen,
// returning its display column (accounting for wide/multi-byte runes) and row.
func (s *TUISession) FindText(substr string) (col, row int, ok bool) {
	for r, line := range s.Lines() {
		if before, _, found := strings.Cut(line, substr); found {
			return ansi.StringWidth(before), r, true
		}
	}
	return 0, 0, false
}

func (s *TUISession) dumpScreen() string {
	screen := s.Screen()
	border := strings.Repeat("-", 72)
	return fmt.Sprintf("+%s+\n%s\n+%s+", border, screen, border)
}

// WaitFor waits until substr appears on the rendered screen.
func (s *TUISession) WaitFor(substr string, timeout time.Duration) {
	s.tb.Helper()
	s.WaitForFunc(fmt.Sprintf("text %q", substr), timeout, func(screen string) bool {
		return strings.Contains(screen, substr)
	})
}

// WaitForAll waits until all substrings appear on the rendered screen.
func (s *TUISession) WaitForAll(timeout time.Duration, substrs ...string) {
	s.tb.Helper()
	desc := fmt.Sprintf("all of %q", substrs)
	s.WaitForFunc(desc, timeout, func(screen string) bool {
		for _, sub := range substrs {
			if !strings.Contains(screen, sub) {
				return false
			}
		}
		return true
	})
}

// WaitForAbsent waits until substr no longer appears on the rendered screen.
func (s *TUISession) WaitForAbsent(substr string, timeout time.Duration) {
	s.tb.Helper()
	s.WaitForFunc(fmt.Sprintf("absence of %q", substr), timeout, func(screen string) bool {
		return !strings.Contains(screen, substr)
	})
}

// WaitForCursorLine waits until a line containing both the cursor glyph "▸" and substr appears.
func (s *TUISession) WaitForCursorLine(substr string, timeout time.Duration) {
	s.tb.Helper()
	s.WaitForFunc("cursor on "+substr, timeout, func(screen string) bool {
		for line := range strings.SplitSeq(screen, "\n") {
			if strings.Contains(line, "▸") && strings.Contains(line, substr) {
				return true
			}
		}
		return false
	})
}

// WaitForFunc polls the rendered screen until pred returns true or timeout elapses.
func (s *TUISession) WaitForFunc(desc string, timeout time.Duration, pred func(screen string) bool) {
	s.tb.Helper()
	if timeout <= 0 {
		timeout = DefaultTUITimeout
	}
	deadline := time.Now().Add(timeout)
	for {
		screen := s.Screen()
		if pred(screen) {
			return
		}
		if exited, code, err := s.exitStatus(); exited {
			waitChanWithTimeout(s.outDone, 250*time.Millisecond)
			screen = s.Screen()
			if pred(screen) {
				return
			}
			s.tb.Fatalf("TUI exited unexpectedly (code %d, err %v) while waiting for %s\n%s", code, err, desc, s.dumpScreen())
		}
		if time.Now().After(deadline) {
			s.tb.Fatalf("timed out after %s waiting for %s\n%s", timeout, desc, s.dumpScreen())
		}
		time.Sleep(TUIPollInterval)
	}
}

func (s *TUISession) sendBytes(p []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.ptmx.Write(p)
}

// SendText writes raw text to the PTY.
func (s *TUISession) SendText(text string) {
	s.sendBytes([]byte(text))
}

// PressEnter sends Enter to the PTY.
func (s *TUISession) PressEnter() { s.sendBytes([]byte("\r")) }

// PressEsc sends Escape to the PTY.
func (s *TUISession) PressEsc() { s.sendBytes([]byte("\x1b")) }

// PressTab sends Tab to the PTY.
func (s *TUISession) PressTab() { s.sendBytes([]byte("\t")) }

// PressShiftTab sends Shift+Tab to the PTY.
func (s *TUISession) PressShiftTab() { s.sendBytes([]byte("\x1b[Z")) }

// PressBackspace sends Backspace to the PTY.
func (s *TUISession) PressBackspace() { s.sendBytes([]byte("\x7f")) }

// PressCtrlC sends Ctrl+C to the PTY.
func (s *TUISession) PressCtrlC() { s.sendBytes([]byte("\x03")) }

// PressUp sends Up arrow to the PTY.
func (s *TUISession) PressUp() { s.sendBytes([]byte("\x1b[A")) }

// PressDown sends Down arrow to the PTY.
func (s *TUISession) PressDown() { s.sendBytes([]byte("\x1b[B")) }

// PressRight sends Right arrow to the PTY.
func (s *TUISession) PressRight() { s.sendBytes([]byte("\x1b[C")) }

// PressLeft sends Left arrow to the PTY.
func (s *TUISession) PressLeft() { s.sendBytes([]byte("\x1b[D")) }

// PressSpace sends Space to the PTY.
func (s *TUISession) PressSpace() { s.sendBytes([]byte(" ")) }

// Click sends an SGR left mouse click at 0-based (col, row).
func (s *TUISession) Click(col, row int) {
	// SGR mouse mode uses 1-based coordinates.
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dM", col+1, row+1)))
	time.Sleep(15 * time.Millisecond)
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dm", col+1, row+1)))
}

// ClickText locates substr on the rendered screen and clicks it.
func (s *TUISession) ClickText(substr string) {
	s.tb.Helper()
	col, row, ok := s.FindText(substr)
	if !ok {
		s.tb.Fatalf("ClickText: %q not found on screen\n%s", substr, s.dumpScreen())
	}
	s.Click(col, row)
}

// Resize updates both the PTY and vt10x dimensions.
func (s *TUISession) Resize(cols, rows int) {
	s.tb.Helper()
	if err := pty.Setsize(s.ptmx, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	}); err != nil {
		s.tb.Fatalf("pty.Setsize(%d, %d): %v", cols, rows, err)
	}
	s.vt.Resize(cols, rows)
}

// WaitExit waits for the TUI process to exit and returns its exit code.
func (s *TUISession) WaitExit(timeout time.Duration) int {
	s.tb.Helper()
	if timeout <= 0 {
		timeout = DefaultTUITimeout
	}
	if exited, code, _ := s.exitStatus(); exited {
		waitChanWithTimeout(s.outDone, 250*time.Millisecond)
		return code
	}
	select {
	case <-s.waitCh:
		waitChanWithTimeout(s.outDone, 250*time.Millisecond)
		_, code, _ := s.exitStatus()
		return code
	case <-time.After(timeout):
		s.tb.Fatalf("timed out after %s waiting for TUI to exit\n%s", timeout, s.dumpScreen())
		return -1
	}
}

// MustExitZero waits for the TUI process to exit and fails if exit code != 0.
func (s *TUISession) MustExitZero(timeout time.Duration) {
	s.tb.Helper()
	code := s.WaitExit(timeout)
	if code != 0 {
		_, _, err := s.exitStatus()
		s.tb.Fatalf("TUI exited with code %d (err %v), want 0\n%s", code, err, s.dumpScreen())
	}
}
