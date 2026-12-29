package audit_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"conf/internal/audit"
)

func TestDefaultAndResolvePath(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	wantDefault := filepath.Join(stateHome, "conf", "audit.jsonl")
	if got := audit.DefaultPath(); got != wantDefault {
		t.Fatalf("DefaultPath() = %q, want %q", got, wantDefault)
	}
	if got := audit.ResolvePath("   "); got != wantDefault {
		t.Fatalf("ResolvePath(blank) = %q, want %q", got, wantDefault)
	}
	if got := audit.ResolvePath("/tmp/custom-audit.jsonl"); got != "/tmp/custom-audit.jsonl" {
		t.Fatalf("ResolvePath(abs) = %q, want /tmp/custom-audit.jsonl", got)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := audit.ResolvePath("~/logs/conf.jsonl"); got != filepath.Join(home, "logs", "conf.jsonl") {
		t.Fatalf("ResolvePath(~/) = %q", got)
	}

	t.Setenv("XDG_STATE_HOME", "")
	if got := audit.DefaultPath(); got != filepath.Join(home, ".local", "state", "conf", "audit.jsonl") {
		t.Fatalf("DefaultPath(HOME fallback) = %q", got)
	}
}

func TestParseSince(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 15, 14, 30, 0, 0, time.UTC)

	ts, err := audit.ParseSince("30m", now)
	if err != nil || !ts.Equal(now.Add(-30*time.Minute)) {
		t.Fatalf("ParseSince(30m) = (%v, %v)", ts, err)
	}
	ts, err = audit.ParseSince("7d", now)
	if err != nil || !ts.Equal(now.Add(-7*24*time.Hour)) {
		t.Fatalf("ParseSince(7d) = (%v, %v)", ts, err)
	}
	ts, err = audit.ParseSince("2026-06-01T10:00:00Z", now)
	if err != nil || ts.Year() != 2026 || ts.Month() != 6 || ts.Day() != 1 {
		t.Fatalf("ParseSince(RFC3339) = (%v, %v)", ts, err)
	}
	ts, err = audit.ParseSince("2026-06-10", now)
	if err != nil || ts.Year() != 2026 || ts.Month() != 6 || ts.Day() != 10 {
		t.Fatalf("ParseSince(YYYY-MM-DD) = (%v, %v)", ts, err)
	}

	for _, bad := range []string{"", "   ", "0s", "-5m", "0d", "-2d", "not-a-time"} {
		if _, err := audit.ParseSince(bad, now); err == nil {
			t.Errorf("expected ParseSince(%q) to fail", bad)
		}
	}
}

func TestStoreAppendReadFilterRotateAndClear(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "audit.jsonl")
	store := audit.NewStore(path, 0)

	// Missing file returns empty non-nil slice and 0 cleared.
	entries, err := store.Read(audit.Query{})
	if err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("Read(missing) = (%v, %v)", entries, err)
	}
	cleared, err := store.Clear()
	if err != nil || cleared != 0 {
		t.Fatalf("Clear(missing) = (%d, %v)", cleared, err)
	}

	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	fixtures := []audit.Entry{
		{
			Timestamp:  base,
			Command:    "audio volume set",
			Domain:     "audio",
			Backend:    "wpctl",
			Args:       []string{"audio", "volume", "set", "50%"},
			Mutating:   true,
			Status:     "ok",
			ExitCode:   0,
			DurationMs: 12,
		},
		{
			Timestamp:  base.Add(10 * time.Minute),
			Command:    "display brightness set",
			Domain:     "backlight",
			Backend:    "sysfs",
			Args:       []string{"display", "brightness", "set", "-5%"},
			Mutating:   true,
			Status:     "error",
			ExitCode:   1,
			Error:      "no backlight",
			DurationMs: 5,
		},
		{
			Timestamp:  base.Add(20 * time.Minute),
			Command:    "audio mute toggle",
			Domain:     "audio",
			Backend:    "pactl",
			Args:       []string{"audio", "mute", "toggle"},
			Mutating:   true,
			Status:     "ok",
			ExitCode:   0,
			DurationMs: 8,
		},
	}

	for _, e := range fixtures {
		if err := store.Append(e); err != nil {
			t.Fatalf("Append failed: %v", err)
		}
	}

	// Inject a blank line and malformed JSON line to ensure Read skips them gracefully.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n{not valid json\n\n")
	_ = f.Close()

	all, err := store.Read(audit.Query{})
	if err != nil || len(all) != 3 {
		t.Fatalf("Read(all) = (%d entries, %v)", len(all), err)
	}
	if all[0].Command != "audio volume set" || all[2].Command != "audio mute toggle" {
		t.Fatalf("unexpected order: %+v", all)
	}

	rev, err := store.Read(audit.Query{Reverse: true, Limit: 2})
	if err != nil || len(rev) != 2 {
		t.Fatalf("Read(reverse, limit 2) = (%d entries, %v)", len(rev), err)
	}
	if rev[0].Command != "audio mute toggle" || rev[1].Command != "display brightness set" {
		t.Fatalf("unexpected reverse+limit order: %+v", rev)
	}

	byDomain, err := store.Read(audit.Query{Domain: "AUDIO"})
	if err != nil || len(byDomain) != 2 {
		t.Fatalf("Read(domain=AUDIO) = (%d entries, %v)", len(byDomain), err)
	}
	byBackend, err := store.Read(audit.Query{Backend: "sysfs"})
	if err != nil || len(byBackend) != 1 || byBackend[0].Command != "display brightness set" {
		t.Fatalf("Read(backend=sysfs) = (%+v, %v)", byBackend, err)
	}
	byStatus, err := store.Read(audit.Query{Status: "error"})
	if err != nil || len(byStatus) != 1 || byStatus[0].ExitCode != 1 {
		t.Fatalf("Read(status=error) = (%+v, %v)", byStatus, err)
	}
	byCmd, err := store.Read(audit.Query{Command: "MUTE"})
	if err != nil || len(byCmd) != 1 || byCmd[0].Backend != "pactl" {
		t.Fatalf("Read(command=MUTE) = (%+v, %v)", byCmd, err)
	}
	byWindow, err := store.Read(audit.Query{
		Since: base.Add(5 * time.Minute),
		Until: base.Add(15 * time.Minute),
	})
	if err != nil || len(byWindow) != 1 || byWindow[0].Command != "display brightness set" {
		t.Fatalf("Read(since/until) = (%+v, %v)", byWindow, err)
	}

	cleared, err = store.Clear()
	if err != nil || cleared != 3 {
		t.Fatalf("Clear() = (%d, %v), want 3", cleared, err)
	}
	afterClear, err := store.Read(audit.Query{})
	if err != nil || len(afterClear) != 0 {
		t.Fatalf("Read after Clear = (%d, %v)", len(afterClear), err)
	}
}

func TestStoreRotationAndConcurrency(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	store := audit.NewStore(path, 5)

	for i := range 12 {
		if err := store.Append(audit.Entry{
			Command:  fmt.Sprintf("cmd-%02d", i),
			Mutating: true,
			Status:   "ok",
		}); err != nil {
			t.Fatalf("Append %d failed: %v", i, err)
		}
	}

	got, err := store.Read(audit.Query{})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("expected 5 entries after rotation, got %d", len(got))
	}
	if got[0].Command != "cmd-07" || got[4].Command != "cmd-11" {
		t.Fatalf("unexpected retained entries: %s .. %s", got[0].Command, got[4].Command)
	}

	// Concurrent appends with rotation under -race.
	concurrentPath := filepath.Join(t.TempDir(), "concurrent.jsonl")
	concurrentStore := audit.NewStore(concurrentPath, 20)
	const workers = 6
	const perWorker = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range perWorker {
				if err := concurrentStore.Append(audit.Entry{
					Command:  fmt.Sprintf("w%d-%d", id, i),
					Mutating: true,
					Status:   "ok",
				}); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Append failed: %v", err)
	}
	entries, err := concurrentStore.Read(audit.Query{})
	if err != nil {
		t.Fatalf("concurrent Read failed: %v", err)
	}
	if len(entries) != 20 {
		t.Fatalf("expected 20 rotated entries after concurrent writes, got %d", len(entries))
	}
}
