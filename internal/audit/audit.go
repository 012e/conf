package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const maxScanTokenSize = 1024 * 1024

// Audit entry status values.
const (
	StatusOK    = "ok"
	StatusError = "error"
)

// Default audit log path components.
const (
	appDirName      = "conf"
	auditFileName   = "audit.jsonl"
	fallbackLogFile = "conf-audit.jsonl"
	envXDGStateHome = "XDG_STATE_HOME"
)

// Entry represents a single CLI command invocation recorded in the audit log.
type Entry struct {
	Timestamp  time.Time `json:"timestamp"`
	Command    string    `json:"command"`
	Domain     string    `json:"domain,omitempty"`
	Backend    string    `json:"backend,omitempty"`
	Args       []string  `json:"args"`
	Mutating   bool      `json:"mutating"`
	Status     string    `json:"status"`
	ExitCode   int       `json:"exit_code"`
	Error      string    `json:"error,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	PID        int       `json:"pid"`
}

// Query filters and orders entries returned by Store.Read.
type Query struct {
	Domain  string
	Backend string
	Status  string
	Command string
	Since   time.Time
	Until   time.Time
	Limit   int
	Reverse bool
}

// DefaultPath returns the XDG state path for the audit log.
func DefaultPath() string {
	if xdg := strings.TrimSpace(os.Getenv(envXDGStateHome)); xdg != "" {
		return filepath.Join(xdg, appDirName, auditFileName)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", fallbackLogFile)
	}
	return filepath.Join(home, ".local", "state", appDirName, auditFileName)
}

// ResolvePath resolves a configured audit log path, falling back to DefaultPath
// when empty and expanding a leading "~" or "~/".
func ResolvePath(configured string) string {
	trimmed := strings.TrimSpace(configured)
	if trimmed == "" {
		return DefaultPath()
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			if trimmed == "~" {
				return home
			}
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

// ParseSince parses a relative duration (e.g. "30m", "2h", "7d") or timestamp
// ("YYYY-MM-DD", RFC3339, RFC3339Nano) relative to now.
func ParseSince(raw string, now time.Time) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, errors.New("since value must not be empty")
	}

	// Support "<N>d" day durations which time.ParseDuration does not accept.
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "D") {
		numPart := s[:len(s)-1]
		if days, err := strconv.Atoi(numPart); err == nil {
			if days <= 0 {
				return time.Time{}, fmt.Errorf("invalid --since duration %q: must be positive", raw)
			}
			return now.Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	}

	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return time.Time{}, fmt.Errorf("invalid --since duration %q: must be positive", raw)
		}
		return now.Add(-d), nil
	}

	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts, nil
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts, nil
	}
	if ts, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return ts, nil
	}

	return time.Time{}, fmt.Errorf("invalid --since value %q (expected duration like 30m/2h/7d, YYYY-MM-DD, or RFC3339)", raw)
}

// Store reads, appends, rotates, and clears JSONL audit entries on disk.
type Store struct {
	Path       string
	MaxEntries int
}

// NewStore constructs a Store for path with optional maxEntries retention.
func NewStore(path string, maxEntries int) *Store {
	return &Store{
		Path:       path,
		MaxEntries: maxEntries,
	}
}

const lockFileSuffix = ".lock"

func (s *Store) lockPath() string {
	return s.Path + lockFileSuffix
}

// Append writes an entry to the audit log and enforces MaxEntries in-place under a file lock.
func (s *Store) Append(e Entry) error {
	if s.Path == "" {
		return errors.New("audit store path must not be empty")
	}
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	} else {
		e.Timestamp = e.Timestamp.UTC()
	}
	if e.Args == nil {
		e.Args = []string{}
	}
	if e.PID == 0 {
		e.PID = os.Getpid()
	}

	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return fmt.Errorf("create audit directory: %w", err)
	}

	fileLock := flock.New(s.lockPath())
	if err := fileLock.Lock(); err != nil {
		return fmt.Errorf("lock audit log: %w", err)
	}
	defer func() { _ = fileLock.Unlock() }()

	f, err := os.OpenFile(s.Path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open audit log: %w", err)
	}
	defer func() { _ = f.Close() }()

	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode audit entry: %w", err)
	}
	line = append(line, '\n')

	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return fmt.Errorf("seek audit log end: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}

	if s.MaxEntries > 0 {
		if err := trimFileLines(f, s.MaxEntries); err != nil {
			return err
		}
	}
	return nil
}

func trimFileLines(f *os.File, maxEntries int) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek audit log start: %w", err)
	}
	lines, err := readNonEmptyLines(f)
	if err != nil {
		return fmt.Errorf("read audit log for rotation: %w", err)
	}
	if len(lines) <= maxEntries {
		return nil
	}
	kept := lines[len(lines)-maxEntries:]
	var buf bytes.Buffer
	for _, l := range kept {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind audit log: %w", err)
	}
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("truncate audit log: %w", err)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("rewrite rotated audit log: %w", err)
	}
	return nil
}

func readNonEmptyLines(r io.Reader) ([][]byte, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxScanTokenSize)
	var lines [][]byte
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		cp := make([]byte, len(raw))
		copy(cp, raw)
		lines = append(lines, cp)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

// Read returns audit entries matching q. Missing log files return an empty slice.
func (s *Store) Read(q Query) ([]Entry, error) {
	if s.Path == "" {
		return []Entry{}, nil
	}
	if _, err := os.Stat(s.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, fmt.Errorf("open audit log: %w", err)
	}

	fileLock := flock.New(s.lockPath())
	if err := fileLock.RLock(); err != nil {
		return nil, fmt.Errorf("lock audit log: %w", err)
	}
	defer func() { _ = fileLock.Unlock() }()

	f, err := os.OpenFile(s.Path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, fmt.Errorf("open audit log: %w", err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxScanTokenSize)

	matches := make([]Entry, 0)
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			continue
		}
		if !matchesQuery(e, q) {
			continue
		}
		matches = append(matches, e)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan audit log: %w", err)
	}

	if q.Limit > 0 && len(matches) > q.Limit {
		matches = matches[len(matches)-q.Limit:]
	}

	if q.Reverse {
		for i, j := 0, len(matches)-1; i < j; i, j = i+1, j-1 {
			matches[i], matches[j] = matches[j], matches[i]
		}
	}

	return matches, nil
}

func matchesQuery(e Entry, q Query) bool {
	if q.Domain != "" && !strings.EqualFold(e.Domain, q.Domain) {
		return false
	}
	if q.Backend != "" && !strings.EqualFold(e.Backend, q.Backend) {
		return false
	}
	if q.Status != "" && !strings.EqualFold(e.Status, q.Status) {
		return false
	}
	if q.Command != "" && !strings.Contains(strings.ToLower(e.Command), strings.ToLower(q.Command)) {
		return false
	}
	if !q.Since.IsZero() && e.Timestamp.Before(q.Since) {
		return false
	}
	if !q.Until.IsZero() && e.Timestamp.After(q.Until) {
		return false
	}
	return true
}

// Clear removes all entries from the audit log and returns the number of valid entries cleared.
func (s *Store) Clear() (int, error) {
	if s.Path == "" {
		return 0, nil
	}
	if _, err := os.Stat(s.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("open audit log: %w", err)
	}

	fileLock := flock.New(s.lockPath())
	if err := fileLock.Lock(); err != nil {
		return 0, fmt.Errorf("lock audit log: %w", err)
	}
	defer func() { _ = fileLock.Unlock() }()

	f, err := os.OpenFile(s.Path, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("open audit log: %w", err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxScanTokenSize)
	count := 0
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err == nil {
			count++
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, fmt.Errorf("scan audit log: %w", err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, fmt.Errorf("rewind audit log: %w", err)
	}
	if err := f.Truncate(0); err != nil {
		return 0, fmt.Errorf("truncate audit log: %w", err)
	}
	return count, nil
}
