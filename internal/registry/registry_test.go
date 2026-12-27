package registry_test

import (
	"testing"

	"conf/internal/registry"
)

func TestRegistryPriorityAndFallback(t *testing.T) {
	r := registry.New[string]("audio")
	r.Register(registry.Factory[string]{
		Name:     "amixer",
		Priority: 40,
		Probe:    func() registry.ProbeResult { return registry.OK("ok") },
		New:      func() (string, error) { return "amixer-inst", nil },
	})
	r.Register(registry.Factory[string]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.Fail("daemon down") },
		New:      func() (string, error) { return "wpctl-inst", nil },
	})
	r.Register(registry.Factory[string]{
		Name:     "pactl",
		Priority: 80,
		Probe:    func() registry.ProbeResult { return registry.OK("connected") },
		New:      func() (string, error) { return "pactl-inst", nil },
	})

	got, name, err := r.Detect("")
	if err != nil {
		t.Fatalf("Detect failed: %v", err)
	}
	if name != "pactl" || got != "pactl-inst" {
		t.Fatalf("expected pactl fallback, got %q (%q)", name, got)
	}

	report := r.Inspect("")
	if report.Selected != "pactl" {
		t.Fatalf("expected report.Selected=pactl, got %q", report.Selected)
	}
	if len(report.Backends) != 3 || report.Backends[0].Name != "wpctl" || report.Backends[1].Name != "pactl" {
		t.Fatalf("unexpected backend order: %+v", report.Backends)
	}
	if report.Backends[0].Reason != "daemon down" {
		t.Fatalf("expected skip reason preserved, got %q", report.Backends[0].Reason)
	}
}

func TestRegistryOverride(t *testing.T) {
	r := registry.New[string]("audio")
	r.Register(registry.Factory[string]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.OK("ok") },
		New:      func() (string, error) { return "wpctl", nil },
	})
	r.Register(registry.Factory[string]{
		Name:     "pactl",
		Priority: 80,
		Probe:    func() registry.ProbeResult { return registry.OK("ok") },
		New:      func() (string, error) { return "pactl", nil },
	})

	got, name, err := r.Detect("pactl")
	if err != nil || name != "pactl" || got != "pactl" {
		t.Fatalf("expected override pactl, got %q (%q), err=%v", name, got, err)
	}

	if _, _, err := r.Detect("missing"); err == nil {
		t.Fatalf("expected error for unknown override")
	}

	rep := r.Inspect("pactl")
	if rep.Selected != "pactl" || !rep.Backends[1].Override || !rep.Backends[1].Selected {
		t.Fatalf("unexpected inspect override report: %+v", rep)
	}
}

func TestRegistryDuplicatePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatalf("expected panic on duplicate registration")
		}
	}()
	r := registry.New[int]("test")
	f := registry.Factory[int]{Name: "dup", New: func() (int, error) { return 1, nil }}
	r.Register(f)
	r.Register(f)
}
