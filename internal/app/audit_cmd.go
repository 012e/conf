package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"conf/internal/audit"
	"conf/internal/cli"
	"conf/internal/term"
)

func (a *App) newAuditCmd() *cobra.Command {
	var (
		limit   int
		domain  string
		backend string
		status  string
		command string
		since   string
		oldest  bool
	)

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recorded audit log entries",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if limit < 0 {
				return usageError{err: fmt.Errorf("invalid --limit %d: must be >= 0", limit)}
			}
			normStatus := strings.ToLower(strings.TrimSpace(status))
			if normStatus != "" && normStatus != audit.StatusOK && normStatus != audit.StatusError {
				return usageError{err: fmt.Errorf("invalid --status %q (expected ok or error)", status)}
			}

			var sinceTime time.Time
			if strings.TrimSpace(since) != "" {
				parsed, err := audit.ParseSince(since, time.Now())
				if err != nil {
					return usageError{err: err}
				}
				sinceTime = parsed
			}

			store := audit.NewStore(audit.ResolvePath(a.Config.Audit.Path), a.Config.Audit.MaxEntries)
			entries, err := store.Read(audit.Query{
				Domain:  strings.TrimSpace(domain),
				Backend: strings.TrimSpace(backend),
				Status:  normStatus,
				Command: strings.TrimSpace(command),
				Since:   sinceTime,
				Limit:   limit,
				Reverse: !oldest,
			})
			if err != nil {
				return err
			}

			if a.JSONOutput {
				return a.EmitJSON(cli.NonNilSlice(entries))
			}

			if len(entries) == 0 {
				hasFilter := strings.TrimSpace(domain) != "" ||
					strings.TrimSpace(backend) != "" ||
					normStatus != "" ||
					strings.TrimSpace(command) != "" ||
					!sinceTime.IsZero()
				if hasFilter {
					_, err := fmt.Fprintln(a.Stdout, "no matching audit entries")
					return err
				}
				_, err := fmt.Fprintln(a.Stdout, "no audit entries")
				return err
			}

			p := a.Palette(a.Stdout)
			rows := make([][]string, 0, len(entries))
			for _, e := range entries {
				ts := e.Timestamp.Local().Format("2006-01-02 15:04:05")
				cmdLabel := e.Command
				if cmdLabel == "" {
					cmdLabel = "-"
				}
				backendLabel := e.Backend
				if backendLabel == "" {
					backendLabel = "-"
				}
				statusLabel := p.OK(audit.StatusOK)
				if e.Status != audit.StatusOK {
					statusLabel = p.Err(audit.StatusError)
				}
				durLabel := fmt.Sprintf("%dms", e.DurationMs)
				argsLabel := strings.Join(e.Args, " ")
				if argsLabel == "" {
					argsLabel = "-"
				}
				rows = append(rows, []string{ts, cmdLabel, backendLabel, statusLabel, durLabel, argsLabel})
			}

			_, err = fmt.Fprintln(a.Stdout, p.Table(
				[]string{"TIME", "COMMAND", "BACKEND", "STATUS", "DURATION", "ARGS"},
				rows,
				cli.TableOpts(a.Stdout, term.RightAlign(4), term.NoWrap(0, 2, 3, 4))...,
			))
			return err
		},
	}
	listCmd.Flags().IntVarP(&limit, "limit", "n", 20, "Maximum number of entries to show (0 for all)")
	listCmd.Flags().StringVar(&domain, "domain", "", "Filter by domain name")
	listCmd.Flags().StringVar(&backend, "backend", "", "Filter by backend name")
	listCmd.Flags().StringVar(&status, "status", "", "Filter by status (ok|error)")
	listCmd.Flags().StringVar(&command, "command", "", "Filter by command substring")
	listCmd.Flags().StringVar(&since, "since", "", "Show entries since duration or timestamp (e.g. 30m, 7d, 2026-01-01)")
	listCmd.Flags().BoolVar(&oldest, "oldest", false, "Show oldest matching entries first")

	pathCmd := &cobra.Command{
		Use:   pathKey,
		Short: "Print active audit log file path",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			resolved := audit.ResolvePath(a.Config.Audit.Path)
			if a.JSONOutput {
				return a.EmitJSON(map[string]any{
					pathKey:   resolved,
					"enabled": a.Config.Audit.Enabled,
				})
			}
			_, err := fmt.Fprintln(a.Stdout, resolved)
			return err
		},
	}

	clearCmd := &cobra.Command{
		Use:   "clear",
		Short: "Remove all entries from the audit log",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			resolved := audit.ResolvePath(a.Config.Audit.Path)
			n, err := audit.NewStore(resolved, a.Config.Audit.MaxEntries).Clear()
			if err != nil {
				return err
			}
			if a.JSONOutput {
				return a.EmitJSON(map[string]any{
					pathKey:   resolved,
					"cleared": n,
				})
			}
			switch n {
			case 0:
				_, err = fmt.Fprintln(a.Stdout, "audit log is already empty")
			case 1:
				_, err = fmt.Fprintf(a.Stdout, "cleared 1 audit entry (%s)\n", resolved)
			default:
				_, err = fmt.Fprintf(a.Stdout, "cleared %d audit entries (%s)\n", n, resolved)
			}
			return err
		},
	}

	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Inspect or clear the command audit log",
	}
	cli.MarkSkipAudit(cmd)
	cmd.AddCommand(listCmd, pathCmd, clearCmd)
	return cmd
}
