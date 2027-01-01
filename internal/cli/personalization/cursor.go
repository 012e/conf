package personalization

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

type cursorSetResult struct {
	Backend    string                `json:"backend,omitempty"`
	Theme      string                `json:"theme"`
	Size       int                   `json:"size"`
	Consistent bool                  `json:"consistent"`
	Targets    []domain.CursorTarget `json:"targets,omitempty"`
	Warnings   []string              `json:"warnings,omitempty"`
	DryRun     bool                  `json:"dry_run"`
}

func newCursorCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Cursor, string, error) {
		if env.Cursor == nil {
			return nil, "", errors.New("cursor backend registry is not initialized")
		}
		return env.Cursor.Detect(env.OverrideFor(domain.DomainCursor, override))
	}

	listCmd := &cobra.Command{
		Use:   "list [query]",
		Short: "List installed cursor themes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, name, err := detect()
			if err != nil {
				return err
			}
			cat, ok := b.(domain.CursorThemeCatalog)
			if !ok {
				return fmt.Errorf("cursor tool %q does not support listing themes", name)
			}
			themes, err := cat.ListCursorThemes()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				themes = filterCursorThemes(themes, args[0])
			}
			themes = cli.NonNilSlice(themes)
			if env.JSONOutput {
				return env.EmitJSON(themes)
			}
			return printCursorThemesTable(env, themes)
		},
	}

	getCmd := &cobra.Command{
		Use:   useGet,
		Short: "Show current cursor theme and size",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			st, err := b.GetCursor()
			if err != nil {
				return err
			}
			st.Targets = cli.NonNilSlice(st.Targets)
			if env.JSONOutput {
				return env.EmitJSON(st)
			}
			env.PrintWarnings(st.Warnings)
			return printCursorState(env, st, false)
		},
	}

	var (
		sizeFlag int
		force    bool
		dryRun   bool
	)
	setCmd := &cobra.Command{
		Use:               "set [theme]",
		Short:             "Change cursor theme, size, or both",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeCursorTheme(detect),
		RunE: func(cmd *cobra.Command, args []string) error {
			sizeChanged := cmd.Flags().Changed("size")
			rawTheme := ""
			if len(args) == 1 {
				rawTheme = strings.TrimSpace(args[0])
			}

			if rawTheme == "" && !sizeChanged {
				return errors.New("invalid argument: specify a cursor theme or --size")
			}

			size := 0
			if sizeChanged {
				if err := domain.ValidateCursorSize(sizeFlag); err != nil {
					return err
				}
				size = sizeFlag
			}

			b, _, err := detect()
			if err != nil {
				return err
			}

			theme := ""
			if rawTheme != "" {
				theme = env.ResolveAlias(config.AliasCursors, rawTheme)
				if !force {
					if cat, ok := b.(domain.CursorThemeCatalog); ok {
						themes, listErr := cat.ListCursorThemes()
						if listErr == nil && len(themes) > 0 && !hasCursorTheme(themes, theme) {
							return fmt.Errorf("cursor theme %q not found (pass --force to set it anyway)", theme)
						}
					}
				}
			}

			if !sizeChanged {
				if cur, curErr := b.GetCursor(); curErr == nil && cur.Size == 0 {
					if defStr := env.Config.GetDefault(config.DefaultCursorSize, ""); defStr != "" {
						defSize, convErr := strconv.Atoi(defStr)
						if convErr != nil {
							return fmt.Errorf("invalid argument: invalid default cursor_size %q", defStr)
						}
						if err := domain.ValidateCursorSize(defSize); err != nil {
							return err
						}
						size = defSize
					}
				}
			}

			st, err := b.SetCursor(domain.CursorSetOptions{
				Theme:  theme,
				Size:   size,
				DryRun: dryRun,
			})
			if err != nil {
				return err
			}
			st.Targets = cli.NonNilSlice(st.Targets)
			if env.JSONOutput {
				return env.EmitJSON(cursorSetResult{
					Backend:    st.Backend,
					Theme:      st.Theme,
					Size:       st.Size,
					Consistent: st.Consistent,
					Targets:    st.Targets,
					Warnings:   st.Warnings,
					DryRun:     dryRun,
				})
			}
			env.PrintWarnings(st.Warnings)
			return printCursorState(env, st, dryRun)
		},
	}
	cli.MarkMutating(setCmd)
	setCmd.Flags().IntVar(&sizeFlag, "size", 0, "Cursor size in pixels (1-512)")
	setCmd.Flags().BoolVar(&force, "force", false, "Allow setting a theme not found in local icon directories")
	setCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without writing")

	cmd := &cobra.Command{
		Use:   domain.DomainCursor,
		Short: "List, inspect, or change the desktop cursor",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainCursor)
	_ = cmd.RegisterFlagCompletionFunc("backend", completeCursorBackend(env))
	cmd.AddCommand(listCmd, getCmd, setCmd)
	return cmd
}

func filterCursorThemes(themes []domain.CursorTheme, query string) []domain.CursorTheme {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return themes
	}
	var out []domain.CursorTheme
	for _, t := range themes {
		if strings.Contains(strings.ToLower(t.Name), q) ||
			strings.Contains(strings.ToLower(t.DisplayName), q) ||
			strings.Contains(strings.ToLower(t.Description), q) {
			out = append(out, t)
		}
	}
	return out
}

func hasCursorTheme(themes []domain.CursorTheme, name string) bool {
	for _, t := range themes {
		if t.Name == name {
			return true
		}
	}
	return false
}

func printCursorState(env *cli.Env, st domain.CursorState, dryRun bool) error {
	p := env.Palette(env.Stdout)
	prefix := ""
	if dryRun {
		prefix = p.Dim("[dry-run] ")
	}
	theme := st.Theme
	if theme == "" {
		theme = "(unset)"
	}
	_, err := fmt.Fprintf(env.Stdout, "%stheme=%s size=%d\n", prefix, theme, st.Size)
	return err
}

func printCursorThemesTable(env *cli.Env, themes []domain.CursorTheme) error {
	if len(themes) == 0 {
		_, err := fmt.Fprintln(env.Stdout, "no cursor themes found")
		return err
	}
	p := env.Palette(env.Stdout)
	rows := make([][]string, 0, len(themes))
	for _, t := range themes {
		active := ""
		if t.Active {
			active = p.OK("*")
		}
		rows = append(rows, []string{t.Name, active, t.Description, t.Path})
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table([]string{"THEME", "ACTIVE", "DESCRIPTION", "PATH"}, rows, cli.TableOpts(env.Stdout, term.NoWrap(0, 1))...))
	return err
}
