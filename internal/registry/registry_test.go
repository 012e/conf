package registry_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/registry"
)

func TestRegistryPriorityAndFallback(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestRegistryHas(t *testing.T) {
	t.Parallel()
	r := registry.New[string]("audio")
	r.Register(registry.Factory[string]{
		Name: "wpctl",
		New:  func() (string, error) { return "wpctl", nil },
	})

	if !r.Has("wpctl") {
		t.Fatalf("expected Has(wpctl) to be true")
	}
	if !r.Has(" wpctl ") {
		t.Fatalf("expected Has to trim whitespace")
	}
	if r.Has("pactl") {
		t.Fatalf("expected Has(pactl) to be false")
	}
}

func TestRegistryInspectMatchesDetectOnInitFailure(t *testing.T) {
	t.Parallel()
	t.Run("auto fallback when higher-priority New fails", func(t *testing.T) {
		t.Parallel()
		lowNewCalls := 0
		r := registry.New[string]("audio")
		r.Register(registry.Factory[string]{
			Name:     "wpctl",
			Priority: 100,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New:      func() (string, error) { return "", errors.New("socket missing") },
		})
		r.Register(registry.Factory[string]{
			Name:     "pactl",
			Priority: 80,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New:      func() (string, error) { return "pactl-inst", nil },
		})
		r.Register(registry.Factory[string]{
			Name:     "amixer",
			Priority: 40,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New: func() (string, error) {
				lowNewCalls++
				return "amixer-inst", nil
			},
		})

		_, name, err := r.Detect("")
		if err != nil {
			t.Fatalf("Detect failed: %v", err)
		}
		if name != "pactl" {
			t.Fatalf("expected Detect to select pactl, got %q", name)
		}

		rep := r.Inspect("")
		if rep.Selected != name {
			t.Fatalf("expected Inspect.Selected=%q to match Detect, got %q", name, rep.Selected)
		}
		if rep.Error != "" {
			t.Fatalf("expected no report error, got %q", rep.Error)
		}
		if rep.Backends[0].OK || !strings.Contains(rep.Backends[0].Reason, "init failed: socket missing") {
			t.Fatalf("expected failed backend marked OK=false with init failed reason, got %+v", rep.Backends[0])
		}
		if !rep.Backends[1].Selected || !rep.Backends[1].OK {
			t.Fatalf("expected pactl selected, got %+v", rep.Backends[1])
		}
		if lowNewCalls != 0 {
			t.Fatalf("expected lower-priority New not to be called after selection, got %d", lowNewCalls)
		}
	})

	t.Run("override error when New fails", func(t *testing.T) {
		t.Parallel()
		r := registry.New[string]("audio")
		r.Register(registry.Factory[string]{
			Name:     "wpctl",
			Priority: 100,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New:      func() (string, error) { return "", errors.New("boom") },
		})
		r.Register(registry.Factory[string]{
			Name:     "pactl",
			Priority: 80,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New:      func() (string, error) { return "pactl-inst", nil },
		})

		if _, _, err := r.Detect("wpctl"); err == nil {
			t.Fatalf("expected Detect override to fail")
		}

		rep := r.Inspect("wpctl")
		if rep.Selected != "" {
			t.Fatalf("expected empty Selected on override init failure, got %q", rep.Selected)
		}
		if rep.Error == "" {
			t.Fatalf("expected report.Error on override init failure")
		}
		if !rep.Backends[0].Override || rep.Backends[0].OK || rep.Backends[0].Selected {
			t.Fatalf("unexpected override backend report: %+v", rep.Backends[0])
		}
		if rep.Backends[0].Reason != "init failed: boom" {
			t.Fatalf("expected reason 'init failed: boom', got %q", rep.Backends[0].Reason)
		}
	})

	t.Run("auto all fail when only candidate New fails", func(t *testing.T) {
		t.Parallel()
		r := registry.New[string]("audio")
		r.Register(registry.Factory[string]{
			Name:     "wpctl",
			Priority: 100,
			Probe:    func() registry.ProbeResult { return registry.OK("present") },
			New:      func() (string, error) { return "", errors.New("broken") },
		})

		if _, _, err := r.Detect(""); err == nil {
			t.Fatalf("expected Detect to fail")
		}

		rep := r.Inspect("")
		if rep.Selected != "" || rep.Error != "no available backend" {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if rep.Backends[0].OK || rep.Backends[0].Reason != "init failed: broken" {
			t.Fatalf("unexpected backend report: %+v", rep.Backends[0])
		}
	})
}

func TestRegistryOnDetectObserver(t *testing.T) {
	t.Parallel()
	var events []struct {
		domain  string
		backend string
		err     error
	}

	r := registry.New[string]("audio")
	r.Register(registry.Factory[string]{
		Name:     "wpctl",
		Priority: 100,
		Probe:    func() registry.ProbeResult { return registry.Fail("no pipewire") },
		New:      func() (string, error) { return "wpctl-inst", nil },
	})
	r.Register(registry.Factory[string]{
		Name:     "pactl",
		Priority: 80,
		Probe:    func() registry.ProbeResult { return registry.OK("ready") },
		New:      func() (string, error) { return "pactl-inst", nil },
	})

	r.SetOnDetect(func(domain, backend string, err error) {
		events = append(events, struct {
			domain  string
			backend string
			err     error
		}{domain, backend, err})
	})

	if _, _, err := r.Detect(""); err != nil {
		t.Fatalf("Detect auto failed: %v", err)
	}
	if _, _, err := r.Detect("wpctl"); err == nil {
		t.Fatalf("expected unavailable override error")
	}
	if _, _, err := r.Detect("nonexistent"); err == nil {
		t.Fatalf("expected unknown backend error")
	}

	empty := registry.New[string]("display")
	empty.SetOnDetect(func(domain, backend string, err error) {
		events = append(events, struct {
			domain  string
			backend string
			err     error
		}{domain, backend, err})
	})
	if _, _, err := empty.Detect(""); err == nil {
		t.Fatalf("expected empty registry error")
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 onDetect events, got %d: %+v", len(events), events)
	}
	if events[0].domain != "audio" || events[0].backend != "pactl" || events[0].err != nil {
		t.Errorf("event 0 = %+v, want audio/pactl/nil", events[0])
	}
	if events[1].domain != "audio" || events[1].backend != "wpctl" || events[1].err == nil {
		t.Errorf("event 1 = %+v, want audio/wpctl/err", events[1])
	}
	if events[2].domain != "audio" || events[2].backend != "" || events[2].err == nil {
		t.Errorf("event 2 = %+v, want audio/empty/err", events[2])
	}
	if events[3].domain != "display" || events[3].backend != "" || events[3].err == nil {
		t.Errorf("event 3 = %+v, want display/empty/err", events[3])
	}
}

func TestRegistryFailureKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		probe  registry.ProbeResult
		newErr error
		kind   registry.FailKind
		tool   string
		reason string
	}{
		{name: "fail", probe: registry.Fail("down"), kind: registry.KindUnavailable, reason: "down"},
		{name: "literal", probe: registry.ProbeResult{Reason: "down"}, kind: registry.KindUnavailable, reason: "down"},
		{name: "missing", probe: registry.Missing("xset"), kind: registry.KindMissing, tool: "xset", reason: "xset not found in PATH"},
		{name: "unreachable", probe: registry.Unreachable("iwd", "no reply"), kind: registry.KindUnreachable, tool: "iwd", reason: "no reply"},
		{name: "not applicable", probe: registry.NotApplicable("wayland"), kind: registry.KindNotApplicable, reason: "wayland"},
		{name: "init", probe: registry.OK("ok"), newErr: errors.New("boom"), kind: registry.KindUnavailable, reason: "init failed: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := registry.New[string]("audio")
			r.Register(registry.Factory[string]{
				Name:  "one",
				Probe: func() registry.ProbeResult { return tt.probe },
				New:   func() (string, error) { return "", tt.newErr },
			})

			_, _, err := r.Detect("")
			var got *registry.NoBackendError
			if !errors.As(err, &got) {
				t.Fatalf("expected NoBackendError, got %v", err)
			}
			want := registry.BackendFailure{Name: "one", Kind: tt.kind, Tool: tt.tool, Reason: tt.reason}
			if got.Domain != "audio" || got.Backend != "" || len(got.Failures) != 1 || got.Failures[0] != want {
				t.Fatalf("unexpected error: %+v", got)
			}
			if msg := "audio: no available backend (one: " + tt.reason + ")"; err.Error() != msg {
				t.Fatalf("Error() = %q, want %q", err, msg)
			}

			br := r.Inspect("").Backends[0]
			if br.Kind != tt.kind || br.Tool != tt.tool || br.Package != "" {
				t.Fatalf("unexpected report: %+v", br)
			}

			if tt.newErr != nil {
				return // override init failures are not NoBackendError
			}
			_, _, err = r.Detect("one")
			if !errors.As(err, &got) || got.Backend != "one" || len(got.Failures) != 1 || got.Failures[0] != want {
				t.Fatalf("unexpected override error: %v", err)
			}
			if msg := `audio: backend "one" is unavailable: ` + tt.reason; err.Error() != msg {
				t.Fatalf("Error() = %q, want %q", err, msg)
			}
		})
	}
}

func TestRegistryFailuresInPriorityOrder(t *testing.T) {
	t.Parallel()
	r := registry.New[string]("audio")
	for name, priority := range map[string]int{"low": 1, "high": 2} {
		r.Register(registry.Factory[string]{
			Name:     name,
			Priority: priority,
			Probe:    func() registry.ProbeResult { return registry.Fail("down") },
			New:      func() (string, error) { return "", nil },
		})
	}
	_, _, err := r.Detect("")
	if want := "audio: no available backend (high: down; low: down)"; err == nil || err.Error() != want {
		t.Fatalf("Detect error = %v, want %q", err, want)
	}
}
