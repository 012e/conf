package defaultapps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

type targetEvaluation struct {
	Entries       []domain.MimeDefault
	Consistent    bool
	Default       *domain.DesktopApp
	Fallbacks     []string
	Source        string
	MultipleFiles bool
	ShadowedBy    string
	DistinctIDs   []string
	HasUnset      bool
}

type roleSummary struct {
	Role       string               `json:"role"`
	Consistent bool                 `json:"consistent"`
	Default    *domain.DesktopApp   `json:"default,omitempty"`
	ShadowedBy string               `json:"shadowed_by,omitempty"`
	Entries    []domain.MimeDefault `json:"entries"`
}

type getResult struct {
	Target        string               `json:"target"`
	Kind          string               `json:"kind"`
	ResolvedMimes []string             `json:"resolved_mimes"`
	Consistent    bool                 `json:"consistent"`
	Default       *domain.DesktopApp   `json:"default,omitempty"`
	Fallbacks     []string             `json:"fallbacks,omitempty"`
	Source        string               `json:"source,omitempty"`
	ShadowedBy    string               `json:"shadowed_by,omitempty"`
	Entries       []domain.MimeDefault `json:"entries"`
}

type setResult struct {
	Target        string            `json:"target"`
	Kind          string            `json:"kind"`
	ResolvedMimes []string          `json:"resolved_mimes"`
	Default       domain.DesktopApp `json:"default"`
	Fallbacks     []string          `json:"fallbacks,omitempty"`
	Desktop       string            `json:"desktop,omitempty"`
	DryRun        bool              `json:"dry_run"`
	ShadowedBy    string            `json:"shadowed_by,omitempty"`
}

type unsetResult struct {
	Target        string   `json:"target"`
	Kind          string   `json:"kind"`
	ResolvedMimes []string `json:"resolved_mimes"`
	Removed       []string `json:"removed"`
	Desktop       string   `json:"desktop,omitempty"`
	DryRun        bool     `json:"dry_run"`
}

type targetResolver func(b domain.DefaultApps, raw string) (resolvedTarget, error)

// New builds the default-apps command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.DefaultApps, string, error) {
		if env.DefaultApps == nil {
			return nil, "", fmt.Errorf("default-apps backend registry is not initialized")
		}
		ov := env.OverrideFor(env.DefaultApps.Domain(), override)
		if ov == "" && env.DefaultApps.Domain() != domain.DomainDefaultApps {
			ov = env.OverrideFor(domain.DomainDefaultApps, "")
		}
		if ov == "" && env.DefaultApps.Domain() != config.AliasDefaultApps {
			ov = env.OverrideFor(config.AliasDefaultApps, "")
		}
		return env.DefaultApps.Detect(ov)
	}

	detectManager := func(action string) (domain.DefaultApps, domain.DefaultAppsManager, error) {
		b, name, err := detect()
		if err != nil {
			return nil, nil, err
		}
		mgr, ok := b.(domain.DefaultAppsManager)
		if !ok {
			return nil, nil, fmt.Errorf("default-apps backend %q does not support %s (try --backend mimeapps)", name, action)
		}
		return b, mgr, nil
	}

	var listDesktop string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List default applications for built-in roles",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			desktop := strings.TrimSpace(listDesktop)
			summaries := make([]roleSummary, 0, len(builtInRoles))
			evals := make([]targetEvaluation, 0, len(builtInRoles))
			for _, role := range builtInRoles {
				ev, err := evaluateMimes(b, role.Mimes, desktop)
				if err != nil {
					return fmt.Errorf("read defaults for role %q: %w", role.Name, err)
				}
				evals = append(evals, ev)
				summaries = append(summaries, roleSummary{
					Role:       role.Name,
					Consistent: ev.Consistent,
					Default:    ev.Default,
					ShadowedBy: ev.ShadowedBy,
					Entries:    cli.NonNilSlice(ev.Entries),
				})
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(summaries))
			}
			return printRolesTable(env, evals)
		},
	}
	listCmd.Flags().StringVar(&listDesktop, "desktop", "", "Filter by desktop environment (e.g. KDE, GNOME, sway)")
	_ = listCmd.RegisterFlagCompletionFunc("desktop", completeDesktop)

	roleGetCmd := newGetCmd(
		env, detect,
		"get <role>",
		"Show the default application for a built-in role",
		completeRoleTarget(),
		func(_ domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveRoleTarget(raw, "get")
		},
	)
	roleSetCmd := newSetCmd(
		env, detect,
		"set <role> <app> [fallback...]",
		"Set the default application for a built-in role",
		completeRoleSet(env, detect),
		func(_ domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveRoleTarget(raw, "set")
		},
	)
	roleUnsetCmd := newUnsetCmd(
		env, detectManager,
		"unset <role>",
		"Remove the user default for a built-in role",
		func(desktop *string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return completeRoleUnsetTarget(detectManager, desktop)
		},
		func(_ domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveRoleTarget(raw, "unset")
		},
	)

	var mimeListDesktop string
	mimeListCmd := &cobra.Command{
		Use:   "list",
		Short: "List all configured MIME type associations",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, mgr, err := detectManager("listing all configured MIME types")
			if err != nil {
				return err
			}
			entries, err := mgr.ListConfigured(strings.TrimSpace(mimeListDesktop))
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(entries))
			}
			return printConfiguredTable(env, entries)
		},
	}
	mimeListCmd.Flags().StringVar(&mimeListDesktop, "desktop", "", "Filter by desktop environment (e.g. KDE, GNOME, sway)")
	_ = mimeListCmd.RegisterFlagCompletionFunc("desktop", completeDesktop)

	mimeGetCmd := newGetCmd(
		env, detect,
		"get <target>",
		"Show the default application for an extension, scheme, wildcard, or MIME type",
		completeMimeTarget(detect),
		func(b domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveMimeTarget(b, raw, "get")
		},
	)
	mimeSetCmd := newSetCmd(
		env, detect,
		"set <target> <app> [fallback...]",
		"Set the default application for an extension, scheme, wildcard, or MIME type",
		completeMimeSet(env, detect),
		func(b domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveMimeTarget(b, raw, "set")
		},
	)
	mimeUnsetCmd := newUnsetCmd(
		env, detectManager,
		"unset <target>",
		"Remove the user default for an extension, scheme, wildcard, or MIME type",
		func(desktop *string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return completeMimeUnsetTarget(detect, detectManager, desktop)
		},
		func(b domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveMimeTarget(b, raw, "unset")
		},
	)

	roleCmd := &cobra.Command{
		Use:   "role",
		Short: "Manage default applications for built-in roles",
		Long:  "List, inspect, set, or unset default applications for built-in roles: " + strings.Join(roleNames(), ", ") + ".",
	}
	roleCmd.AddCommand(listCmd, roleGetCmd, roleSetCmd, roleUnsetCmd)

	mimeCmd := &cobra.Command{
		Use:   targetKindMIME,
		Short: "Low-level overrides for MIME types, extensions, and URI schemes",
	}
	mimeCmd.AddCommand(mimeListCmd, mimeGetCmd, mimeSetCmd, mimeUnsetCmd)

	cmd := &cobra.Command{
		Use:   domain.DomainDefaultApps,
		Short: "Manage default applications by role or MIME type",
		Long:  "Manage default applications for built-in roles (" + strings.Join(roleNames(), ", ") + ") or low-level MIME types, extensions, and URI schemes.",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainDefaultApps)
	cmd.AddCommand(roleCmd, mimeCmd)
	return cmd
}

func newGetCmd(
	env *cli.Env,
	detect func() (domain.DefaultApps, string, error),
	use, short string,
	validArgs func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective),
	resolve targetResolver,
) *cobra.Command {
	var getDesktop string
	cmd := &cobra.Command{
		Use:               use,
		Short:             short,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: validArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			target, err := resolve(b, args[0])
			if err != nil {
				return err
			}
			ev, err := evaluateMimes(b, target.Mimes, strings.TrimSpace(getDesktop))
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(getResult{
					Target:        target.Raw,
					Kind:          target.Kind,
					ResolvedMimes: cli.NonNilSlice(target.Mimes),
					Consistent:    ev.Consistent,
					Default:       ev.Default,
					Fallbacks:     ev.Fallbacks,
					Source:        ev.Source,
					ShadowedBy:    ev.ShadowedBy,
					Entries:       cli.NonNilSlice(ev.Entries),
				})
			}
			return printGetResult(env, target, ev)
		},
	}
	cmd.Flags().StringVar(&getDesktop, "desktop", "", "Evaluate defaults for a specific desktop environment (e.g. KDE, GNOME, sway)")
	_ = cmd.RegisterFlagCompletionFunc("desktop", completeDesktop)
	return cmd
}

func newSetCmd(
	env *cli.Env,
	detect func() (domain.DefaultApps, string, error),
	use, short string,
	validArgs func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective),
	resolve targetResolver,
) *cobra.Command {
	var setDesktop string
	var setForce bool
	var setDryRun bool
	cmd := &cobra.Command{
		Use:               use,
		Short:             short,
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: validArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			target, err := resolve(b, args[0])
			if err != nil {
				return err
			}
			installed, err := b.ListInstalled()
			if err != nil {
				return fmt.Errorf("list installed applications: %w", err)
			}

			apps := make([]domain.DesktopApp, 0, len(args)-1)
			desktopIDs := make([]string, 0, len(args)-1)
			seenIDs := make(map[string]bool, len(args)-1)
			for _, rawApp := range args[1:] {
				app, err := resolveApp(env, installed, rawApp, setForce)
				if err != nil {
					return err
				}
				key := strings.ToLower(app.ID)
				if seenIDs[key] {
					continue
				}
				seenIDs[key] = true
				apps = append(apps, app)
				desktopIDs = append(desktopIDs, app.ID)
			}

			primary := apps[0]
			var fallbacks []string
			if len(desktopIDs) > 1 {
				fallbacks = desktopIDs[1:]
			}

			if !env.JSONOutput && primary.Installed && len(primary.MimeTypes) > 0 {
				warnUnadvertisedMimes(env, primary, target.Mimes)
			}

			desktop := strings.TrimSpace(setDesktop)
			if setDryRun {
				if env.JSONOutput {
					return env.EmitJSON(setResult{
						Target:        target.Raw,
						Kind:          target.Kind,
						ResolvedMimes: cli.NonNilSlice(target.Mimes),
						Default:       primary,
						Fallbacks:     fallbacks,
						Desktop:       desktop,
						DryRun:        true,
					})
				}
				return printSetDryRun(env, target, primary, fallbacks, desktop)
			}

			for _, mime := range target.Mimes {
				if err := b.SetDefault(mime, desktopIDs, desktop); err != nil {
					return fmt.Errorf("set default for %s: %w", mime, err)
				}
			}

			var shadowedBy string
			if desktop == "" {
				var shadowedPaths []string
				seenShadow := map[string]bool{}
				for _, mime := range target.Mimes {
					md, err := b.GetDefault(mime, "")
					if err != nil || md.ShadowedBy == "" {
						continue
					}
					if shadowedBy == "" {
						shadowedBy = md.ShadowedBy
					}
					if !seenShadow[md.ShadowedBy] {
						seenShadow[md.ShadowedBy] = true
						shadowedPaths = append(shadowedPaths, shortenPath(md.ShadowedBy))
					}
				}
				if !env.JSONOutput && len(shadowedPaths) > 0 {
					pErr := env.Palette(env.Stderr)
					_, _ = fmt.Fprintf(env.Stderr, "%s default is overridden by desktop-specific config %s (use --desktop to update it)\n", pErr.Warn("warning:"), strings.Join(shadowedPaths, ", "))
				}
			}

			if env.JSONOutput {
				return env.EmitJSON(setResult{
					Target:        target.Raw,
					Kind:          target.Kind,
					ResolvedMimes: cli.NonNilSlice(target.Mimes),
					Default:       primary,
					Fallbacks:     fallbacks,
					Desktop:       desktop,
					DryRun:        false,
					ShadowedBy:    shadowedBy,
				})
			}

			return printSetResult(env, target, primary, fallbacks, desktop)
		},
	}
	cmd.Flags().StringVar(&setDesktop, "desktop", "", "Write defaults to a desktop-specific config file (e.g. KDE, GNOME, sway)")
	cmd.Flags().BoolVar(&setForce, "force", false, "Allow setting an uninstalled .desktop ID")
	cmd.Flags().BoolVar(&setDryRun, "dry-run", false, "Preview changes without modifying config files")
	_ = cmd.RegisterFlagCompletionFunc("desktop", completeDesktop)
	return cli.MarkMutating(cmd)
}

func newUnsetCmd(
	env *cli.Env,
	detectManager func(string) (domain.DefaultApps, domain.DefaultAppsManager, error),
	use, short string,
	makeValidArgs func(desktop *string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective),
	resolve targetResolver,
) *cobra.Command {
	var unsetDesktop string
	var unsetDryRun bool
	cmd := &cobra.Command{
		Use:               use,
		Short:             short,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: makeValidArgs(&unsetDesktop),
		RunE: func(_ *cobra.Command, args []string) error {
			b, mgr, err := detectManager("unsetting defaults")
			if err != nil {
				return err
			}
			target, err := resolve(b, args[0])
			if err != nil {
				return err
			}

			desktop := strings.TrimSpace(unsetDesktop)
			var removed []string
			if unsetDryRun {
				configured, err := mgr.ListConfigured(desktop)
				if err != nil {
					return err
				}
				cfgSet := make(map[string]bool, len(configured))
				for _, entry := range configured {
					cfgSet[strings.ToLower(strings.TrimSpace(entry.MimeType))] = true
				}
				for _, mime := range target.Mimes {
					if cfgSet[strings.ToLower(mime)] {
						removed = append(removed, mime)
					}
				}
				if env.JSONOutput {
					return env.EmitJSON(unsetResult{
						Target:        target.Raw,
						Kind:          target.Kind,
						ResolvedMimes: cli.NonNilSlice(target.Mimes),
						Removed:       cli.NonNilSlice(removed),
						Desktop:       desktop,
						DryRun:        true,
					})
				}
				if len(removed) == 0 {
					_, err = fmt.Fprintf(env.Stdout, "already unset: %s\n", target.Raw)
					return err
				}
				_, err = fmt.Fprintf(env.Stdout, "would unset %s (%s)\n", target.Raw, strings.Join(removed, ", "))
				return err
			}

			for _, mime := range target.Mimes {
				ok, err := mgr.UnsetDefault(mime, desktop)
				if err != nil {
					return fmt.Errorf("unset default for %s: %w", mime, err)
				}
				if ok {
					removed = append(removed, mime)
				}
			}
			if env.JSONOutput {
				return env.EmitJSON(unsetResult{
					Target:        target.Raw,
					Kind:          target.Kind,
					ResolvedMimes: cli.NonNilSlice(target.Mimes),
					Removed:       cli.NonNilSlice(removed),
					Desktop:       desktop,
					DryRun:        false,
				})
			}
			if len(removed) == 0 {
				_, err = fmt.Fprintf(env.Stdout, "already unset: %s\n", target.Raw)
				return err
			}
			_, err = fmt.Fprintf(env.Stdout, "unset %s (%s)\n", target.Raw, strings.Join(removed, ", "))
			return err
		},
	}
	cmd.Flags().StringVar(&unsetDesktop, "desktop", "", "Remove defaults from a desktop-specific config file (e.g. KDE, GNOME, sway)")
	cmd.Flags().BoolVar(&unsetDryRun, "dry-run", false, "Preview removals without modifying config files")
	_ = cmd.RegisterFlagCompletionFunc("desktop", completeDesktop)
	return cli.MarkMutating(cmd)
}

func evaluateMimes(b domain.DefaultApps, mimes []string, desktop string) (targetEvaluation, error) {
	entries := make([]domain.MimeDefault, 0, len(mimes))
	seenStates := map[string]bool{}
	var distinctIDs []string
	var hasUnset bool
	var shadowedBy string

	distinctSources := map[string]bool{}
	var firstSource string

	for _, mime := range mimes {
		md, err := b.GetDefault(mime, desktop)
		if err != nil {
			return targetEvaluation{}, err
		}
		if md.MimeType == "" {
			md.MimeType = mime
		}
		entries = append(entries, md)

		if md.ShadowedBy != "" && shadowedBy == "" {
			shadowedBy = md.ShadowedBy
		}
		if md.Source != "" {
			if firstSource == "" {
				firstSource = md.Source
			}
			distinctSources[md.Source] = true
		}

		if md.Default == nil {
			hasUnset = true
			seenStates[""] = true
			continue
		}
		idKey := strings.ToLower(md.Default.ID)
		if !seenStates[idKey] {
			seenStates[idKey] = true
			distinctIDs = append(distinctIDs, md.Default.ID)
		}
	}

	ev := targetEvaluation{
		Entries:       entries,
		Consistent:    len(seenStates) <= 1,
		ShadowedBy:    shadowedBy,
		DistinctIDs:   distinctIDs,
		HasUnset:      hasUnset,
		MultipleFiles: len(distinctSources) > 1,
	}
	if len(distinctSources) == 1 {
		ev.Source = firstSource
	}
	if ev.Consistent && len(entries) > 0 {
		ev.Default = entries[0].Default
		ev.Fallbacks = entries[0].Fallbacks
	}
	return ev, nil
}

func printRolesTable(env *cli.Env, evals []targetEvaluation) error {
	p := env.Palette(env.Stdout)
	rows := make([][]string, 0, len(builtInRoles))
	for i, role := range builtInRoles {
		ev := evals[i]
		appCol, idCol, fileCol := formatEvalColumns(p, ev)
		rows = append(rows, []string{role.Name, appCol, idCol, fileCol})
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table(
		[]string{"ROLE", colHeaderApp, colHeaderDesktopID, "FILE"},
		rows,
		cli.TableOpts(env.Stdout, term.NoWrap(0))...,
	))
	return err
}

func formatEvalColumns(p term.Palette, ev targetEvaluation) (appCol, idCol, fileCol string) {
	fileCol = "-"
	if ev.MultipleFiles {
		fileCol = "multiple"
	} else if ev.Source != "" {
		fileCol = shortenPath(ev.Source)
	}

	if !ev.Consistent {
		n := len(ev.DistinctIDs)
		if ev.HasUnset {
			n++
		}
		summary := append([]string(nil), ev.DistinctIDs...)
		if ev.HasUnset {
			summary = append(summary, "(unset)")
		}
		return p.Warn(fmt.Sprintf("mixed (%d)", n)), strings.Join(summary, ", "), fileCol
	}

	if ev.Default == nil {
		return p.Dim("(unset)"), "-", fileCol
	}
	if !ev.Default.Installed {
		return p.Warn("missing"), fmt.Sprintf("%s (missing)", ev.Default.ID), fileCol
	}
	return appDisplayName(ev.Default), ev.Default.ID, fileCol
}

func printConfiguredTable(env *cli.Env, entries []domain.MimeDefault) error {
	if len(entries) == 0 {
		_, err := fmt.Fprintln(env.Stdout, "no configured MIME type associations")
		return err
	}
	p := env.Palette(env.Stdout)
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		appCol, idCol := formatEntryAppColumns(p, e.Default)
		fbCol := "-"
		if len(e.Fallbacks) > 0 {
			fbCol = strings.Join(e.Fallbacks, ", ")
		}
		rows = append(rows, []string{e.MimeType, appCol, idCol, fbCol})
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table(
		[]string{"MIME TYPE", colHeaderApp, colHeaderDesktopID, "FALLBACKS"},
		rows,
		cli.TableOpts(env.Stdout)...,
	))
	return err
}

func formatEntryAppColumns(p term.Palette, app *domain.DesktopApp) (appCol, idCol string) {
	if app == nil {
		return p.Dim("(unset)"), "-"
	}
	if !app.Installed {
		return p.Warn("missing"), fmt.Sprintf("%s (missing)", app.ID)
	}
	return appDisplayName(app), app.ID
}

func printGetResult(env *cli.Env, target resolvedTarget, ev targetEvaluation) error {
	p := env.Palette(env.Stdout)
	pErr := env.Palette(env.Stderr)

	targetLabel := formatTargetLabel(target)
	if ev.Consistent {
		if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("target:"), targetLabel); err != nil {
			return err
		}
		var defStr string
		switch {
		case ev.Default == nil:
			defStr = p.Dim("(unset)")
		case !ev.Default.Installed:
			defStr = fmt.Sprintf("%s (%s)", ev.Default.ID, p.Warn("missing"))
		default:
			defStr = formatAppLabel(*ev.Default)
		}
		if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("default:"), defStr); err != nil {
			return err
		}
		if len(ev.Fallbacks) > 0 {
			if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("fallbacks:"), strings.Join(ev.Fallbacks, ", ")); err != nil {
				return err
			}
		}
		if ev.MultipleFiles {
			if _, err := fmt.Fprintf(env.Stdout, "%s multiple\n", p.Key("file:")); err != nil {
				return err
			}
		} else if ev.Source != "" {
			if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("file:"), shortenPath(ev.Source)); err != nil {
				return err
			}
		}
		if ev.Default != nil && !ev.Default.Installed {
			_, _ = fmt.Fprintf(env.Stderr, "%s desktop entry %q is not installed\n", pErr.Warn("note:"), ev.Default.ID)
		}
		if ev.ShadowedBy != "" {
			_, _ = fmt.Fprintf(env.Stderr, "%s overridden by desktop-specific config %s\n", pErr.Warn("note:"), shortenPath(ev.ShadowedBy))
		}
		return nil
	}

	if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("target:"), targetLabel); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.Key("default:"), p.Warn("mixed")); err != nil {
		return err
	}
	rows := make([][]string, 0, len(ev.Entries))
	seenMissing := map[string]bool{}
	seenShadow := map[string]bool{}
	for _, e := range ev.Entries {
		appCol, idCol := formatEntryAppColumns(p, e.Default)
		rows = append(rows, []string{e.MimeType, appCol, idCol, shortenPath(e.Source)})
		if e.Default != nil && !e.Default.Installed && !seenMissing[e.Default.ID] {
			seenMissing[e.Default.ID] = true
			_, _ = fmt.Fprintf(env.Stderr, "%s desktop entry %q is not installed\n", pErr.Warn("note:"), e.Default.ID)
		}
		if e.ShadowedBy != "" && !seenShadow[e.ShadowedBy] {
			seenShadow[e.ShadowedBy] = true
			_, _ = fmt.Fprintf(env.Stderr, "%s overridden by desktop-specific config %s\n", pErr.Warn("note:"), shortenPath(e.ShadowedBy))
		}
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table(
		[]string{"MIME TYPE", colHeaderApp, colHeaderDesktopID, "FILE"},
		rows,
		cli.TableOpts(env.Stdout)...,
	))
	return err
}

func formatTargetLabel(target resolvedTarget) string {
	if target.Kind == targetKindMIME {
		return target.Raw
	}
	if len(target.Mimes) == 1 {
		return fmt.Sprintf("%s (%s)", target.Raw, target.Mimes[0])
	}
	return fmt.Sprintf("%s (%d MIME types)", target.Raw, len(target.Mimes))
}

func warnUnadvertisedMimes(env *cli.Env, primary domain.DesktopApp, mimes []string) {
	advertised := make(map[string]bool, len(primary.MimeTypes))
	for _, mt := range primary.MimeTypes {
		advertised[strings.ToLower(strings.TrimSpace(mt))] = true
	}
	var missing []string
	for _, mt := range mimes {
		if !advertised[strings.ToLower(mt)] {
			missing = append(missing, mt)
		}
	}
	if len(missing) == 0 {
		return
	}
	pErr := env.Palette(env.Stderr)
	_, _ = fmt.Fprintf(env.Stderr, "%s %s does not advertise support for %s\n", pErr.Warn("note:"), formatAppLabel(primary), strings.Join(missing, ", "))
}

func printSetDryRun(env *cli.Env, target resolvedTarget, primary domain.DesktopApp, fallbacks []string, desktop string) error {
	var extra []string
	if len(fallbacks) > 0 {
		extra = append(extra, "fallbacks: "+strings.Join(fallbacks, ", "))
	}
	if desktop != "" {
		extra = append(extra, "desktop: "+desktop)
	}
	suffix := ""
	if len(extra) > 0 {
		suffix = " [" + strings.Join(extra, "; ") + "]"
	}
	_, err := fmt.Fprintf(env.Stdout, "would set %s -> %s%s (%s)\n", target.Raw, formatAppLabel(primary), suffix, strings.Join(target.Mimes, ", "))
	return err
}

func printSetResult(env *cli.Env, target resolvedTarget, primary domain.DesktopApp, fallbacks []string, desktop string) error {
	var extra []string
	if len(fallbacks) > 0 {
		extra = append(extra, "fallbacks: "+strings.Join(fallbacks, ", "))
	}
	if desktop != "" {
		extra = append(extra, "desktop: "+desktop)
	}
	suffix := ""
	if len(extra) > 0 {
		suffix = " [" + strings.Join(extra, "; ") + "]"
	}
	_, err := fmt.Fprintf(env.Stdout, "default %s: %s%s\n", target.Raw, formatAppLabel(primary), suffix)
	return err
}

func appDisplayName(app *domain.DesktopApp) string {
	if app == nil {
		return "-"
	}
	if name := strings.TrimSpace(app.Name); name != "" {
		return name
	}
	return app.ID
}

func shortenPath(p string) string {
	if p == "" {
		return "-"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(p, prefix) {
		return "~" + p[len(home):]
	}
	return p
}
