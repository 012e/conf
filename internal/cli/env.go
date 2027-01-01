package cli

import (
	"io"
	"strings"

	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/term"
)

// DomainRegistry is the type-erased view of a domain registry used by doctor and config loading.
type DomainRegistry interface {
	Domain() string
	Has(name string) bool
	Names() []string
	Inspect(override string) registry.DomainReport
	SetOnDetect(fn func(domain, backend string, err error))
}

// Env holds shared CLI runtime state, IO streams, config, and domain registries.
type Env struct {
	Config     *config.Config
	ConfigPath string
	Runner     execx.Runner
	Stdout     io.Writer
	Stderr     io.Writer

	JSONOutput bool
	ColorMode  string
	NoColor    bool

	Audio       *registry.Registry[domain.Audio]
	Display     *registry.Registry[domain.Display]
	Backlight   *registry.Registry[domain.Backlight]
	Session     *registry.Registry[domain.Session]
	ScreenOff   *registry.Registry[domain.IdleTimer]
	Sleep       *registry.Registry[domain.IdleTimer]
	Power       *registry.Registry[domain.Power]
	Battery     *registry.Registry[domain.Battery]
	Bluetooth   *registry.Registry[domain.Bluetooth]
	Wifi        *registry.Registry[domain.Wifi]
	Notify      *registry.Registry[domain.Notify]
	DefaultApps *registry.Registry[domain.DefaultApps]
	DefaultDirs *registry.Registry[domain.DefaultDirs]
	Background  *registry.Registry[domain.Background]
	Cursor      *registry.Registry[domain.Cursor]
	ColorScheme *registry.Registry[domain.ColorScheme]

	mutated bool
}

// MarkMutated records that the currently executing command performed a state mutation at runtime.
func (e *Env) MarkMutated() {
	if e != nil {
		e.mutated = true
	}
}

// WasMutated reports whether MarkMutated was called during the current command execution.
func (e *Env) WasMutated() bool {
	if e == nil {
		return false
	}
	return e.mutated
}

// ResetAuditState clears per-execution audit tracking state.
func (e *Env) ResetAuditState() {
	if e != nil {
		e.mutated = false
	}
}

// EffectiveColorMode resolves --no-color and --color.
func (e *Env) EffectiveColorMode() string {
	if e.NoColor {
		return term.ColorNever
	}
	return e.ColorMode
}

// Palette returns the active lipgloss palette for writer w.
func (e *Env) Palette(w io.Writer) term.Palette {
	if e.JSONOutput {
		return term.Plain()
	}
	return term.NewPalette(w, e.EffectiveColorMode())
}

// OverrideFor returns the scoped flag override when non-empty, or the config override for domainName.
func (e *Env) OverrideFor(domainName, flagOverride string) string {
	if v := strings.TrimSpace(flagOverride); v != "" {
		return v
	}
	return e.Config.BackendOverride(domainName)
}

// ResolveAlias resolves a configured alias within a single scope.
func (e *Env) ResolveAlias(scope, query string) string {
	return e.Config.ResolveAlias(scope, query)
}

// Registries returns all non-nil domain registries in canonical order.
func (e *Env) Registries() []DomainRegistry {
	var regs []DomainRegistry
	if e.Audio != nil {
		regs = append(regs, e.Audio)
	}
	if e.Display != nil {
		regs = append(regs, e.Display)
	}
	if e.Backlight != nil {
		regs = append(regs, e.Backlight)
	}
	if e.Session != nil {
		regs = append(regs, e.Session)
	}
	if e.ScreenOff != nil {
		regs = append(regs, e.ScreenOff)
	}
	if e.Sleep != nil {
		regs = append(regs, e.Sleep)
	}
	if e.Power != nil {
		regs = append(regs, e.Power)
	}
	if e.Battery != nil {
		regs = append(regs, e.Battery)
	}
	if e.Bluetooth != nil {
		regs = append(regs, e.Bluetooth)
	}
	if e.Wifi != nil {
		regs = append(regs, e.Wifi)
	}
	if e.Notify != nil {
		regs = append(regs, e.Notify)
	}
	if e.DefaultApps != nil {
		regs = append(regs, e.DefaultApps)
	}
	if e.DefaultDirs != nil {
		regs = append(regs, e.DefaultDirs)
	}
	if e.Background != nil {
		regs = append(regs, e.Background)
	}
	if e.Cursor != nil {
		regs = append(regs, e.Cursor)
	}
	if e.ColorScheme != nil {
		regs = append(regs, e.ColorScheme)
	}
	return regs
}

// RegisteredDomains returns the domain names of all non-nil registries.
func (e *Env) RegisteredDomains() []string {
	regs := e.Registries()
	domains := make([]string, len(regs))
	for i, r := range regs {
		domains[i] = r.Domain()
	}
	return domains
}
