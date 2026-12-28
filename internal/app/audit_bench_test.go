package app

import (
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"conf/internal/audit"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

func newBenchApp(b *testing.B, enabled bool, auditPath string, maxEntries int) *App {
	b.Helper()
	cfg := config.Default()
	cfg.Audit.Enabled = enabled
	cfg.Audit.Path = auditPath
	cfg.Audit.MaxEntries = maxEntries

	a := New(cfg, filepath.Join(b.TempDir(), "config.toml"), nil, io.Discard, io.Discard)
	a.ColorMode = "never"

	audioReg := registry.New[domain.Audio]("audio")
	audioReg.Register(registry.Factory[domain.Audio]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("stubbed") },
		New: func() (domain.Audio, error) {
			return stubAudioNoSwitch{status: domain.AudioStatus{Backend: "wpctl", Volume: 50}}, nil
		},
	})
	a.Audio = audioReg
	return a
}

func BenchmarkExecuteAuditDisabled(b *testing.B) {
	a := newBenchApp(b, false, "", 0)
	args := []string{"audio", "volume", "set", "50%"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if code := a.Execute(args); code != 0 {
			b.Fatalf("Execute exited %d", code)
		}
	}
}

func BenchmarkExecuteAuditEnabled(b *testing.B) {
	auditPath := filepath.Join(b.TempDir(), "audit.jsonl")
	a := newBenchApp(b, true, auditPath, 0)
	args := []string{"audio", "volume", "set", "50%"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if code := a.Execute(args); code != 0 {
			b.Fatalf("Execute exited %d", code)
		}
	}
}

func BenchmarkExecuteAuditEnabledRotating1000(b *testing.B) {
	auditPath := filepath.Join(b.TempDir(), "audit.jsonl")
	store := audit.NewStore(auditPath, 1000)
	for i := 0; i < 1000; i++ {
		if err := store.Append(audit.Entry{
			Command:  fmt.Sprintf("audio volume set %d", i),
			Domain:   "audio",
			Backend:  "wpctl",
			Args:     []string{"audio", "volume", "set", "50%"},
			Mutating: true,
			Status:   "ok",
		}); err != nil {
			b.Fatalf("seed Append: %v", err)
		}
	}

	a := newBenchApp(b, true, auditPath, 1000)
	args := []string{"audio", "volume", "set", "50%"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if code := a.Execute(args); code != 0 {
			b.Fatalf("Execute exited %d", code)
		}
	}
}
