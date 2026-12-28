package audit_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"conf/internal/audit"
)

func seedBenchStore(b *testing.B, store *audit.Store, count int) {
	b.Helper()
	domains := []string{"audio", "backlight", "display", "keyboard", "default-dirs"}
	backends := []string{"wpctl", "sysfs", "xrandr", "setxkbmap", "user-dirs"}
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	for i := 0; i < count; i++ {
		idx := i % len(domains)
		status := "ok"
		exitCode := 0
		if i%10 == 0 {
			status = "error"
			exitCode = 1
		}
		if err := store.Append(audit.Entry{
			Timestamp:  base.Add(time.Duration(i) * time.Second),
			Command:    fmt.Sprintf("%s set", domains[idx]),
			Domain:     domains[idx],
			Backend:    backends[idx],
			Args:       []string{domains[idx], "set", "50%"},
			Mutating:   true,
			Status:     status,
			ExitCode:   exitCode,
			DurationMs: 4,
			PID:        1234,
		}); err != nil {
			b.Fatalf("seed Append %d: %v", i, err)
		}
	}
}

func BenchmarkStoreAppendUnlimited(b *testing.B) {
	store := audit.NewStore(filepath.Join(b.TempDir(), "audit.jsonl"), 0)
	entry := audit.Entry{
		Command:    "audio volume set",
		Domain:     "audio",
		Backend:    "wpctl",
		Args:       []string{"audio", "volume", "set", "50%"},
		Mutating:   true,
		Status:     "ok",
		ExitCode:   0,
		DurationMs: 3,
		PID:        1234,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := store.Append(entry); err != nil {
			b.Fatalf("Append: %v", err)
		}
	}
}

func BenchmarkStoreAppendWithRotation(b *testing.B) {
	store := audit.NewStore(filepath.Join(b.TempDir(), "audit.jsonl"), 1000)
	seedBenchStore(b, store, 1000)

	entry := audit.Entry{
		Command:    "audio volume set",
		Domain:     "audio",
		Backend:    "wpctl",
		Args:       []string{"audio", "volume", "set", "50%"},
		Mutating:   true,
		Status:     "ok",
		ExitCode:   0,
		DurationMs: 3,
		PID:        1234,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := store.Append(entry); err != nil {
			b.Fatalf("Append: %v", err)
		}
	}
}

func BenchmarkStoreAppendParallel(b *testing.B) {
	store := audit.NewStore(filepath.Join(b.TempDir(), "audit.jsonl"), 1000)
	seedBenchStore(b, store, 1000)

	entry := audit.Entry{
		Command:    "audio volume set",
		Domain:     "audio",
		Backend:    "wpctl",
		Args:       []string{"audio", "volume", "set", "50%"},
		Mutating:   true,
		Status:     "ok",
		ExitCode:   0,
		DurationMs: 3,
		PID:        1234,
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := store.Append(entry); err != nil {
				b.Errorf("Append: %v", err)
			}
		}
	})
}

func BenchmarkStoreRead(b *testing.B) {
	store := audit.NewStore(filepath.Join(b.TempDir(), "audit.jsonl"), 0)
	seedBenchStore(b, store, 1000)

	b.Run("Latest20", func(b *testing.B) {
		q := audit.Query{Limit: 20, Reverse: true}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if _, err := store.Read(q); err != nil {
				b.Fatalf("Read: %v", err)
			}
		}
	})

	b.Run("FilteredDomainStatus", func(b *testing.B) {
		q := audit.Query{Domain: "audio", Status: "ok", Limit: 20, Reverse: true}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if _, err := store.Read(q); err != nil {
				b.Fatalf("Read: %v", err)
			}
		}
	})

	b.Run("All1000", func(b *testing.B) {
		q := audit.Query{}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if _, err := store.Read(q); err != nil {
				b.Fatalf("Read: %v", err)
			}
		}
	})
}
