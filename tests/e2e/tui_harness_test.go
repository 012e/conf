//go:build e2e

package e2e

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

const (
	defaultTUICols    = 120
	defaultTUIRows    = 36
	defaultTUITimeout = 5 * time.Second
	tuiPollInterval   = 20 * time.Millisecond
)

type tuiConfig struct {
	cols int
	rows int
	env  []envOption
}

type tuiOption func(*tuiConfig)

func withTUISize(cols, rows int) tuiOption {
	return func(c *tuiConfig) {
		c.cols = cols
		c.rows = rows
	}
}

func withTUIEnv(opts ...envOption) tuiOption {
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

// tuiSession runs the compiled conf binary inside a real PTY connected to a
// concurrency-safe vt10x virtual terminal emulator.
type tuiSession struct {
	t       *testing.T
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

func startTUI(t *testing.T, args []string, opts ...tuiOption) *tuiSession {
	t.Helper()

	cfg := tuiConfig{
		cols: defaultTUICols,
		rows: defaultTUIRows,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	bin := confBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, args...)

	env := os.Environ()
	defaultEnv := []envOption{
		withEnv("TERM", "xterm-256color"),
		withEnv("COLORTERM", "truecolor"),
		withEnv("COLORFGBG", "15;0"),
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
		t.Fatalf("start PTY for conf %v: %v", args, err)
	}

	s := &tuiSession{
		t:       t,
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

	t.Cleanup(s.Close)
	return s
}

func (s *tuiSession) Close() {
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

func (s *tuiSession) isExited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited
}

func (s *tuiSession) exitStatus() (exited bool, code int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited, s.exitCode, s.exitErr
}

// Screen returns the current rendered terminal screen as plain text.
func (s *tuiSession) Screen() string {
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

func (s *tuiSession) Lines() []string {
	return strings.Split(s.Screen(), "\n")
}

func (s *tuiSession) IsAltScreen() bool {
	s.vt.Lock()
	m := s.vt.Mode()
	s.vt.Unlock()
	return m&vt10x.ModeAltScreen != 0
}

// FindText locates the first occurrence of substr on the rendered screen,
// returning its display column (accounting for wide/multi-byte runes) and row.
func (s *tuiSession) FindText(substr string) (col, row int, ok bool) {
	for r, line := range s.Lines() {
		if before, _, ok := strings.Cut(line, substr); ok {
			return ansi.StringWidth(before), r, true
		}
	}
	return 0, 0, false
}

func (s *tuiSession) dumpScreen() string {
	screen := s.Screen()
	border := strings.Repeat("-", 72)
	return fmt.Sprintf("+%s+\n%s\n+%s+", border, screen, border)
}

func (s *tuiSession) WaitFor(substr string, timeout time.Duration) {
	s.t.Helper()
	s.WaitForFunc(fmt.Sprintf("text %q", substr), timeout, func(screen string) bool {
		return strings.Contains(screen, substr)
	})
}

func (s *tuiSession) WaitForAll(timeout time.Duration, substrs ...string) {
	s.t.Helper()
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

func (s *tuiSession) WaitForAbsent(substr string, timeout time.Duration) {
	s.t.Helper()
	s.WaitForFunc(fmt.Sprintf("absence of %q", substr), timeout, func(screen string) bool {
		return !strings.Contains(screen, substr)
	})
}

func (s *tuiSession) WaitForFunc(desc string, timeout time.Duration, pred func(screen string) bool) {
	s.t.Helper()
	if timeout <= 0 {
		timeout = defaultTUITimeout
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
			s.t.Fatalf("TUI exited unexpectedly (code %d, err %v) while waiting for %s\n%s", code, err, desc, s.dumpScreen())
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out after %s waiting for %s\n%s", timeout, desc, s.dumpScreen())
		}
		time.Sleep(tuiPollInterval)
	}
}

func (s *tuiSession) sendBytes(p []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.ptmx.Write(p)
}

func (s *tuiSession) SendText(text string) {
	s.sendBytes([]byte(text))
}

func (s *tuiSession) PressEnter()     { s.sendBytes([]byte("\r")) }
func (s *tuiSession) PressEsc()       { s.sendBytes([]byte("\x1b")) }
func (s *tuiSession) PressTab()       { s.sendBytes([]byte("\t")) }
func (s *tuiSession) PressShiftTab()  { s.sendBytes([]byte("\x1b[Z")) }
func (s *tuiSession) PressBackspace() { s.sendBytes([]byte("\x7f")) }
func (s *tuiSession) PressCtrlC()     { s.sendBytes([]byte("\x03")) }
func (s *tuiSession) PressUp()        { s.sendBytes([]byte("\x1b[A")) }
func (s *tuiSession) PressDown()      { s.sendBytes([]byte("\x1b[B")) }
func (s *tuiSession) PressRight()     { s.sendBytes([]byte("\x1b[C")) }
func (s *tuiSession) PressLeft()      { s.sendBytes([]byte("\x1b[D")) }
func (s *tuiSession) PressSpace()     { s.sendBytes([]byte(" ")) }

func (s *tuiSession) Click(col, row int) {
	// SGR mouse mode uses 1-based coordinates.
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dM", col+1, row+1)))
	time.Sleep(15 * time.Millisecond)
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dm", col+1, row+1)))
}

func (s *tuiSession) ClickText(substr string) {
	s.t.Helper()
	col, row, ok := s.FindText(substr)
	if !ok {
		s.t.Fatalf("ClickText: %q not found on screen\n%s", substr, s.dumpScreen())
	}
	s.Click(col, row)
}

func (s *tuiSession) Drag(fromCol, fromRow, toCol, toRow int) {
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dM", fromCol+1, fromRow+1)))
	time.Sleep(15 * time.Millisecond)
	steps := max(absInt(toCol-fromCol), absInt(toRow-fromRow))
	if steps == 0 {
		steps = 1
	}
	for i := 1; i <= steps; i++ {
		x := fromCol + (toCol-fromCol)*i/steps
		y := fromRow + (toRow-fromRow)*i/steps
		s.sendBytes([]byte(fmt.Sprintf("\x1b[<32;%d;%dM", x+1, y+1)))
		time.Sleep(10 * time.Millisecond)
	}
	s.sendBytes([]byte(fmt.Sprintf("\x1b[<0;%d;%dm", toCol+1, toRow+1)))
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (s *tuiSession) Resize(cols, rows int) {
	s.t.Helper()
	if err := pty.Setsize(s.ptmx, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	}); err != nil {
		s.t.Fatalf("pty.Setsize(%d, %d): %v", cols, rows, err)
	}
	s.vt.Resize(cols, rows)
}

func (s *tuiSession) WaitExit(timeout time.Duration) int {
	s.t.Helper()
	if timeout <= 0 {
		timeout = defaultTUITimeout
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
		s.t.Fatalf("timed out after %s waiting for TUI to exit\n%s", timeout, s.dumpScreen())
		return -1
	}
}

func (s *tuiSession) MustExitZero(timeout time.Duration) {
	s.t.Helper()
	code := s.WaitExit(timeout)
	if code != 0 {
		_, _, err := s.exitStatus()
		s.t.Fatalf("TUI exited with code %d (err %v), want 0\n%s", code, err, s.dumpScreen())
	}
}
