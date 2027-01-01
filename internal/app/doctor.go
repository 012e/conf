package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/pkghint"
	"conf/internal/registry"
	"conf/internal/term"
)

func (a *App) newDoctorCmd() *cobra.Command {
	var overrides []string
	var verbose bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check which system tools conf detected and is using",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			regs := a.Registries()
			domainOverrides := map[string]string{}
			appliedBare := map[string]string{}

			allBackends := map[string]struct{}{}
			regByDomain := make(map[string]cli.DomainRegistry, len(regs))
			for _, r := range regs {
				regByDomain[r.Domain()] = r
				for _, name := range r.Names() {
					allBackends[name] = struct{}{}
				}
			}

			for _, raw := range overrides {
				entry := strings.TrimSpace(raw)
				if entry == "" {
					return usageError{err: fmt.Errorf("invalid --backend value %q (must not be empty)", raw)}
				}
				if dom, name, ok := strings.Cut(entry, "="); ok {
					domainFilter := strings.TrimSpace(dom)
					backendFilter := strings.TrimSpace(name)
					if domainFilter == "" || backendFilter == "" {
						return usageError{err: fmt.Errorf("invalid --backend override %q (expected domain=name)", raw)}
					}
					r, found := regByDomain[domainFilter]
					if !found {
						return usageError{err: fmt.Errorf("unknown domain %q", domainFilter)}
					}
					if !r.Has(backendFilter) {
						avail := r.Names()
						if len(avail) == 0 {
							return usageError{err: fmt.Errorf("unknown backend %q for domain %q", backendFilter, domainFilter)}
						}
						return usageError{err: fmt.Errorf("unknown backend %q for domain %q (available: %s)", backendFilter, domainFilter, strings.Join(avail, ", "))}
					}
					if prev, exists := domainOverrides[domainFilter]; exists && prev != backendFilter {
						return usageError{err: fmt.Errorf("conflicting --backend overrides for domain %q: %q and %q", domainFilter, prev, backendFilter)}
					}
					domainOverrides[domainFilter] = backendFilter
					continue
				}

				matched := false
				for _, r := range regs {
					if r.Has(entry) {
						matched = true
						if prev, exists := appliedBare[r.Domain()]; exists && prev != entry {
							return usageError{err: fmt.Errorf("conflicting --backend overrides for domain %q: %q and %q", r.Domain(), prev, entry)}
						}
						appliedBare[r.Domain()] = entry
					}
				}
				if !matched {
					avail := make([]string, 0, len(allBackends))
					for name := range allBackends {
						avail = append(avail, name)
					}
					sort.Strings(avail)
					if len(avail) == 0 {
						return usageError{err: fmt.Errorf("unknown backend %q", entry)}
					}
					return usageError{err: fmt.Errorf("unknown backend %q (available: %s)", entry, strings.Join(avail, ", "))}
				}
			}

			reports := make([]registry.DomainReport, 0, len(regs))
			inEffect := make(map[string]string, len(regs))
			for _, r := range regs {
				domOverride := a.Config.BackendOverride(r.Domain())
				if v, ok := appliedBare[r.Domain()]; ok {
					domOverride = v
				}
				if v, ok := domainOverrides[r.Domain()]; ok {
					domOverride = v
				}
				inEffect[r.Domain()] = strings.TrimSpace(domOverride)
				reports = append(reports, r.Inspect(domOverride))
			}

			resolver := a.packageResolver()
			for _, dr := range reports {
				for i := range dr.Backends {
					br := &dr.Backends[i]
					if !br.OK && br.Tool != "" {
						br.Package, _ = resolver.Package(br.Tool)
					}
				}
			}

			if a.JSONOutput {
				return a.EmitJSON(map[string]any{
					"config_path": a.ConfigPath,
					"domains":     reports,
				})
			}
			write := a.writeDoctorSummary
			if verbose {
				write = a.writeDoctorDetails
			}
			if err := write(reports); err != nil {
				return err
			}
			for _, dr := range reports {
				for _, line := range domainHints(dr, inEffect[dr.Domain], resolver) {
					if _, err := fmt.Fprintln(a.Stdout, line); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&overrides, "backend", nil, "Force a tool override (name or domain=name; repeatable)")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Show every tool with its priority, status and details")
	return cmd
}

// writeDoctorSummary prints the tool in use for each domain.
func (a *App) writeDoctorSummary(reports []registry.DomainReport) error {
	p := a.Palette(a.Stdout)
	rows := make([][]string, 0, len(reports))
	for _, dr := range reports {
		tool := dr.Selected
		if tool == "" {
			tool = p.ErrBold("none")
		}
		rows = append(rows, []string{dr.Domain, tool})
	}
	_, err := fmt.Fprintln(a.Stdout, p.Table([]string{"DOMAIN", "TOOL"}, rows, cli.TableOpts(a.Stdout, term.NoWrap(0, 1))...))
	return err
}

// writeDoctorDetails prints every tool of each domain with its priority and status.
func (a *App) writeDoctorDetails(reports []registry.DomainReport) error {
	p := a.Palette(a.Stdout)
	if _, err := fmt.Fprintf(a.Stdout, "config: %s  color: %s\n", a.ConfigPath, p.ProfileName()); err != nil {
		return err
	}
	var rows [][]string
	for _, dr := range reports {
		domainLabel := dr.Domain
		if len(dr.Backends) == 0 {
			status := p.ErrBold("NONE")
			details := ""
			if dr.Error != "" {
				details = p.Err(dr.Error)
			}
			rows = append(rows, []string{domainLabel, "", "", status, details})
			continue
		}
		colDomain := domainLabel
		var others []string
		for _, br := range dr.Backends {
			if br.OtherDesktop && !br.Override {
				others = append(others, br.Name)
				continue
			}
			mark := failMark(br.Kind)
			reason := br.Reason
			if br.Selected {
				mark = p.OKBold("ACTIVE")
			} else if br.OK {
				mark = "ready"
			}
			if br.Override {
				reason = strings.TrimSpace(reason + " " + p.Warn("[override]"))
			}
			rows = append(rows, []string{
				colDomain,
				br.Name,
				fmt.Sprintf("%d", br.Priority),
				mark,
				reason,
			})
			colDomain = ""
		}
		if len(others) > 0 {
			rows = append(rows, []string{colDomain, "(others)", "", failMark(registry.KindNotApplicable), "for other desktops: " + strings.Join(others, ", ")})
		}
	}
	_, err := fmt.Fprintln(a.Stdout, p.Table([]string{"DOMAIN", "TOOL", "PRI", "STATUS", "DETAILS"}, rows, cli.TableOpts(a.Stdout, term.RightAlign(2), term.NoWrap(0, 1, 2, 3))...))
	return err
}

// failMark is the STATUS cell for a backend that cannot be used.
func failMark(kind registry.FailKind) string {
	switch kind {
	case registry.KindMissing, registry.KindUnreachable:
		return string(kind)
	case registry.KindNotApplicable:
		return "n/a"
	default:
		return "unavailable"
	}
}

// domainHints returns "domain: hint" lines for a domain without a selected
// backend. A non-empty override limits the hints to that backend.
func domainHints(dr registry.DomainReport, override string, resolver pkghint.Resolver) []string {
	if dr.Selected != "" {
		return nil
	}
	var failures []registry.BackendFailure
	for _, br := range dr.Backends {
		if br.OK || (override != "" && br.Name != override) {
			continue
		}
		failures = append(failures, registry.BackendFailure{Name: br.Name, Kind: br.Kind, Tool: br.Tool, Reason: br.Reason})
	}
	lines := installHints(failures, resolver)
	for i, line := range lines {
		lines[i] = dr.Domain + ": " + strings.ToLower(line[:1]) + line[1:]
	}
	return lines
}
