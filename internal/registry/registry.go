package registry

import (
	"fmt"
	"sort"
	"strings"
)

// UnknownBackendError reports that an explicitly requested backend is not registered for a domain.
type UnknownBackendError struct {
	Domain    string
	Backend   string
	Available []string
}

func (e *UnknownBackendError) Error() string {
	return fmt.Sprintf("%s: unknown backend %q (available: %s)", e.Domain, e.Backend, strings.Join(e.Available, ", "))
}

// FailKind classifies why a backend cannot be used.
type FailKind string

const (
	// KindMissing means a required tool is not installed.
	KindMissing FailKind = "missing"
	// KindUnreachable means a service did not answer: it may be stopped or not installed.
	KindUnreachable FailKind = "unreachable"
	// KindNotApplicable means wrong session, desktop or hardware; installing nothing helps.
	KindNotApplicable FailKind = "not-applicable"
	// KindUnavailable covers any other failure.
	KindUnavailable FailKind = "unavailable"
)

// ProbeResult describes whether a backend factory can operate in the current environment.
// A failure with an empty Kind is treated as KindUnavailable.
type ProbeResult struct {
	OK     bool
	Reason string
	Kind   FailKind
	Tool   string
	// OtherDesktop is set by the OtherDesktop constructor.
	OtherDesktop bool
}

// OK returns a passing ProbeResult with an optional reason.
func OK(reason string) ProbeResult {
	return ProbeResult{OK: true, Reason: reason}
}

// Fail returns a failing ProbeResult explaining why the backend was skipped.
func Fail(reason string) ProbeResult {
	return ProbeResult{Kind: KindUnavailable, Reason: reason}
}

// Missing returns a failing ProbeResult for a tool that is not installed.
func Missing(tool string) ProbeResult {
	return ProbeResult{Kind: KindMissing, Tool: tool, Reason: tool + " not found in PATH"}
}

// Unreachable returns a failing ProbeResult for a service that did not answer.
func Unreachable(tool, reason string) ProbeResult {
	return ProbeResult{Kind: KindUnreachable, Tool: tool, Reason: reason}
}

// NotApplicable returns a failing ProbeResult for an unsupported environment.
func NotApplicable(reason string) ProbeResult {
	return ProbeResult{Kind: KindNotApplicable, Reason: reason}
}

// OtherDesktop is NotApplicable for a backend that serves a desktop other than the running one.
// Text output folds these together, because there are many and none of them can be fixed.
func OtherDesktop(reason string) ProbeResult {
	return ProbeResult{Kind: KindNotApplicable, Reason: reason, OtherDesktop: true}
}

// failure converts a failing probe result into a BackendFailure.
func (p ProbeResult) failure(name string) BackendFailure {
	kind := p.Kind
	if kind == "" {
		kind = KindUnavailable
	}
	return BackendFailure{Name: name, Kind: kind, Tool: p.Tool, Reason: p.Reason, OtherDesktop: p.OtherDesktop}
}

// BackendFailure explains why a single backend could not be used.
type BackendFailure struct {
	Name   string
	Kind   FailKind
	Tool   string
	Reason string
	// OtherDesktop marks a backend that serves a desktop other than the running one.
	OtherDesktop bool
}

// NoBackendError reports that no usable backend was found for a domain.
type NoBackendError struct {
	Domain   string
	Backend  string           // explicit override; empty for auto-detection
	Failures []BackendFailure // in resolution priority order
}

func (e *NoBackendError) Error() string {
	reasons := make([]string, 0, len(e.Failures))
	var others []string
	for _, f := range e.Failures {
		switch {
		case e.Backend != "":
			reasons = append(reasons, f.Reason)
		case f.OtherDesktop:
			others = append(others, f.Name)
		default:
			reasons = append(reasons, f.Name+": "+f.Reason)
		}
	}
	if len(others) > 0 {
		reasons = append(reasons, "for other desktops: "+strings.Join(others, ", "))
	}
	joined := strings.Join(reasons, "; ")
	if e.Backend != "" {
		return fmt.Sprintf("%s: backend %q is unavailable: %s", e.Domain, e.Backend, joined)
	}
	return fmt.Sprintf("%s: no available backend (%s)", e.Domain, joined)
}

// Factory registers a backend constructor with priority and environment probing.
type Factory[T any] struct {
	Name     string
	Priority int
	Probe    func() ProbeResult
	New      func() (T, error)
}

// BackendReport captures the probe status and selection outcome for a single factory.
type BackendReport struct {
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	OK       bool   `json:"ok"`
	Reason   string `json:"reason"`
	Selected bool   `json:"selected"`
	Override bool   `json:"override,omitempty"`
	// Kind and Tool are set for failed backends only.
	Kind FailKind `json:"kind,omitempty"`
	Tool string   `json:"tool,omitempty"`
	// Package is not set by the registry; the app layer fills it.
	Package string `json:"package,omitempty"`
	// OtherDesktop lets text output fold the backend away. JSON consumers have Kind and Reason.
	OtherDesktop bool `json:"-"`
}

// DomainReport captures the full inspection outcome for a domain registry.
type DomainReport struct {
	Domain   string          `json:"domain"`
	Selected string          `json:"selected"`
	Error    string          `json:"error,omitempty"`
	Backends []BackendReport `json:"backends"`
}

// Registry holds backend factories for a single domain and resolves the best match.
type Registry[T any] struct {
	domain    string
	factories []Factory[T]
	onDetect  func(domain, backend string, err error)
}

// SetOnDetect registers an optional callback invoked when Detect resolves or fails.
func (r *Registry[T]) SetOnDetect(fn func(domain, backend string, err error)) {
	r.onDetect = fn
}

func (r *Registry[T]) notifyDetect(domain, backend string, err error) {
	if r.onDetect != nil {
		r.onDetect(domain, backend, err)
	}
}

// New creates a new Registry for the given domain name.
func New[T any](domain string) *Registry[T] {
	return &Registry[T]{domain: domain}
}

// Domain returns the domain name managed by this registry.
func (r *Registry[T]) Domain() string {
	return r.domain
}

// Register adds a backend factory to the registry.
// It panics on duplicate names or missing Name/New to catch wiring bugs at startup.
func (r *Registry[T]) Register(f Factory[T]) {
	if strings.TrimSpace(f.Name) == "" {
		panic(fmt.Sprintf("registry %q: factory name must not be empty", r.domain))
	}
	if f.New == nil {
		panic(fmt.Sprintf("registry %q: factory %q must define New", r.domain, f.Name))
	}
	for _, existing := range r.factories {
		if existing.Name == f.Name {
			panic(fmt.Sprintf("registry %q: duplicate factory %q", r.domain, f.Name))
		}
	}
	if f.Probe == nil {
		f.Probe = func() ProbeResult { return OK("always available") }
	}
	r.factories = append(r.factories, f)
}

// sorted returns a copy of registered factories ordered by Priority desc, then Name asc.
func (r *Registry[T]) sorted() []Factory[T] {
	out := make([]Factory[T], len(r.factories))
	copy(out, r.factories)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Names returns all registered factory names in resolution priority order.
func (r *Registry[T]) Names() []string {
	sorted := r.sorted()
	names := make([]string, len(sorted))
	for i, f := range sorted {
		names[i] = f.Name
	}
	return names
}

// Has reports whether a factory with the given name is registered.
func (r *Registry[T]) Has(name string) bool {
	name = strings.TrimSpace(name)
	for _, f := range r.factories {
		if f.Name == name {
			return true
		}
	}
	return false
}

// Detect resolves and instantiates a backend.
// Resolution order:
//  1. Explicit override (if non-empty)
//  2. Highest-priority factory whose Probe() returns OK
func (r *Registry[T]) Detect(override string) (T, string, error) {
	var zero T
	override = strings.TrimSpace(override)

	if override != "" {
		for _, f := range r.factories {
			if f.Name == override {
				res := f.Probe()
				if !res.OK {
					err := &NoBackendError{
						Domain:   r.domain,
						Backend:  override,
						Failures: []BackendFailure{res.failure(f.Name)},
					}
					r.notifyDetect(r.domain, f.Name, err)
					return zero, "", err
				}
				inst, err := f.New()
				if err != nil {
					wrapped := fmt.Errorf("%s: init backend %q: %w", r.domain, override, err)
					r.notifyDetect(r.domain, f.Name, wrapped)
					return zero, "", wrapped
				}
				r.notifyDetect(r.domain, f.Name, nil)
				return inst, f.Name, nil
			}
		}
		err := &UnknownBackendError{
			Domain:    r.domain,
			Backend:   override,
			Available: r.Names(),
		}
		r.notifyDetect(r.domain, "", err)
		return zero, "", err
	}

	sorted := r.sorted()
	if len(sorted) == 0 {
		err := fmt.Errorf("%s: no backends registered", r.domain)
		r.notifyDetect(r.domain, "", err)
		return zero, "", err
	}

	var failures []BackendFailure
	for _, f := range sorted {
		res := f.Probe()
		if !res.OK {
			failures = append(failures, res.failure(f.Name))
			continue
		}
		inst, err := f.New()
		if err != nil {
			failures = append(failures, BackendFailure{Name: f.Name, Kind: KindUnavailable, Reason: "init failed: " + err.Error()})
			continue
		}
		r.notifyDetect(r.domain, f.Name, nil)
		return inst, f.Name, nil
	}
	err := &NoBackendError{Domain: r.domain, Failures: failures}
	r.notifyDetect(r.domain, "", err)
	return zero, "", err
}

// Inspect probes every registered factory and verifies initialization of the selected candidate.
func (r *Registry[T]) Inspect(override string) DomainReport {
	override = strings.TrimSpace(override)
	sorted := r.sorted()

	report := DomainReport{
		Domain:   r.domain,
		Backends: make([]BackendReport, 0, len(sorted)),
	}

	overrideFound := false
	for _, f := range sorted {
		res := f.Probe()
		br := BackendReport{
			Name:     f.Name,
			Priority: f.Priority,
			OK:       res.OK,
			Reason:   res.Reason,
		}
		if !res.OK {
			failed := res.failure(f.Name)
			br.Kind, br.Tool, br.OtherDesktop = failed.Kind, failed.Tool, failed.OtherDesktop
		}
		if override != "" && f.Name == override {
			overrideFound = true
			br.Override = true
			if res.OK {
				if _, err := f.New(); err != nil {
					br.OK = false
					br.Kind = KindUnavailable
					br.Reason = "init failed: " + err.Error()
					report.Error = fmt.Sprintf("override %q init failed: %v", override, err)
				} else {
					br.Selected = true
					report.Selected = f.Name
				}
			} else {
				report.Error = fmt.Sprintf("override %q is unavailable: %s", override, res.Reason)
			}
		} else if override == "" && report.Selected == "" && res.OK {
			if _, err := f.New(); err != nil {
				br.OK = false
				br.Kind = KindUnavailable
				br.Reason = "init failed: " + err.Error()
			} else {
				br.Selected = true
				report.Selected = f.Name
			}
		}
		report.Backends = append(report.Backends, br)
	}

	if override != "" && !overrideFound {
		report.Error = fmt.Sprintf("unknown override backend %q", override)
	} else if override == "" && report.Selected == "" {
		report.Error = "no available backend"
	}

	return report
}
