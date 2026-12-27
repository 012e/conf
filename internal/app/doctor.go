package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/registry"
	"conf/internal/term"
)

func (a *App) newDoctorCmd() *cobra.Command {
	var override string
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check which system tools conf detected and is using",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			override = strings.TrimSpace(override)
			regs := a.Registries()

			domainFilter := ""
			backendFilter := override
			if dom, name, ok := strings.Cut(override, "="); ok {
				domainFilter = strings.TrimSpace(dom)
				backendFilter = strings.TrimSpace(name)
			}

			if override != "" {
				if domainFilter != "" {
					foundDomain := false
					for _, r := range regs {
						if r.Domain() == domainFilter {
							foundDomain = true
							if !r.Has(backendFilter) {
								avail := r.Names()
								if len(avail) == 0 {
									return fmt.Errorf("unknown backend %q for domain %q", backendFilter, domainFilter)
								}
								return fmt.Errorf("unknown backend %q for domain %q (available: %s)", backendFilter, domainFilter, strings.Join(avail, ", "))
							}
						}
					}
					if !foundDomain {
						return fmt.Errorf("unknown domain %q", domainFilter)
					}
				} else {
					matched := false
					seen := map[string]struct{}{}
					for _, r := range regs {
						if r.Has(backendFilter) {
							matched = true
						}
						for _, name := range r.Names() {
							seen[name] = struct{}{}
						}
					}
					if !matched {
						avail := make([]string, 0, len(seen))
						for name := range seen {
							avail = append(avail, name)
						}
						sort.Strings(avail)
						if len(avail) == 0 {
							return fmt.Errorf("unknown backend %q", backendFilter)
						}
						return fmt.Errorf("unknown backend %q (available: %s)", backendFilter, strings.Join(avail, ", "))
					}
				}
			}

			reports := make([]registry.DomainReport, 0, len(regs))
			for _, r := range regs {
				domOverride := a.Config.BackendOverride(r.Domain())
				if domainFilter != "" {
					if r.Domain() == domainFilter {
						domOverride = backendFilter
					}
				} else if backendFilter != "" && r.Has(backendFilter) {
					domOverride = backendFilter
				}
				reports = append(reports, r.Inspect(domOverride))
			}

			if a.JSONOutput {
				return a.EmitJSON(map[string]any{
					"config_path": a.ConfigPath,
					"domains":     reports,
				})
			}
			p := a.Palette(a.Stdout)
			fmt.Fprintf(a.Stdout, "config: %s  color: %s\n", a.ConfigPath, p.ProfileName())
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
				for i, br := range dr.Backends {
					colDomain := ""
					if i == 0 {
						colDomain = domainLabel
					}
					mark := "skip"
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
				}
			}
			fmt.Fprintln(a.Stdout, p.Table([]string{"DOMAIN", "TOOL", "PRI", "STATUS", "DETAILS"}, rows, cli.TableOpts(a.Stdout, term.RightAlign(2))...))
			return nil
		},
	}
	cmd.Flags().StringVar(&override, "backend", "", "Force a tool override (name or domain=name)")
	return cmd
}
