package personalization

import (
	"errors"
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

type backgroundSetResult struct {
	Backend string                   `json:"backend,omitempty"`
	Entries []domain.BackgroundEntry `json:"entries"`
	Source  string                   `json:"source,omitempty"`
	DryRun  bool                     `json:"dry_run"`
}

func newBackgroundCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Background, string, error) {
		if env.Background == nil {
			return nil, "", errors.New("background backend registry is not initialized")
		}
		return env.Background.Detect(env.OverrideFor(domain.DomainBackground, override))
	}

	getCmd := &cobra.Command{
		Use:   "get",
		Short: "Show current desktop background",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			st, err := b.GetBackground()
			if err != nil {
				return err
			}
			st.Entries = cli.NonNilSlice(st.Entries)
			if env.JSONOutput {
				return env.EmitJSON(st)
			}
			return printBackgroundState(env, st, false)
		},
	}

	var (
		modeFlag   string
		outputFlag string
		bgColor    string
		noSave     bool
		dryRun     bool
	)
	setCmd := &cobra.Command{
		Use:   "set [path]",
		Short: "Set desktop wallpaper or solid color",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rawPath := ""
			if len(args) == 1 {
				rawPath = strings.TrimSpace(args[0])
			}
			rawColor := strings.TrimSpace(bgColor)

			if rawPath == "" && rawColor == "" {
				return errors.New("invalid argument: specify an image path or --bg-color")
			}

			normColor := ""
			if rawColor != "" {
				var err error
				normColor, err = domain.NormalizeHexColor(rawColor)
				if err != nil {
					return err
				}
			}

			rawMode := strings.TrimSpace(modeFlag)
			if !cmd.Flags().Changed("mode") || rawMode == "" {
				rawMode = env.Config.GetDefault(config.DefaultBackgroundMode, string(domain.BackgroundModeFill))
			}
			mode, err := domain.ParseBackgroundMode(rawMode)
			if err != nil {
				return err
			}

			absPath := ""
			if rawPath != "" {
				resolved := env.ResolveAlias(config.AliasBackgrounds, rawPath)
				absPath, err = resolveImageFile(resolved)
				if err != nil {
					return err
				}
			}

			b, name, err := detect()
			if err != nil {
				return err
			}

			opts := domain.BackgroundSetOptions{
				Path:   absPath,
				Color:  normColor,
				Mode:   mode,
				Output: strings.TrimSpace(outputFlag),
				Save:   !noSave,
			}

			if dryRun {
				entry := domain.BackgroundEntry{
					Output: opts.Output,
					Path:   opts.Path,
					Color:  opts.Color,
					Mode:   opts.Mode,
				}
				if opts.Path == "" {
					entry.Mode = ""
				}
				st := domain.BackgroundState{
					Backend: name,
					Entries: []domain.BackgroundEntry{entry},
				}
				if env.JSONOutput {
					return env.EmitJSON(backgroundSetResult{
						Backend: st.Backend,
						Entries: cli.NonNilSlice(st.Entries),
						DryRun:  true,
					})
				}
				return printBackgroundState(env, st, true)
			}

			st, err := b.SetBackground(opts)
			if err != nil {
				return err
			}
			st.Entries = cli.NonNilSlice(st.Entries)
			if env.JSONOutput {
				return env.EmitJSON(backgroundSetResult{
					Backend: st.Backend,
					Entries: st.Entries,
					Source:  st.Source,
					DryRun:  false,
				})
			}
			return printBackgroundState(env, st, false)
		},
	}
	cli.MarkMutating(setCmd)
	setCmd.Flags().StringVar(&modeFlag, "mode", "", "Scaling mode (fill|fit|stretch|center|tile|span)")
	setCmd.Flags().StringVar(&outputFlag, "output", "", "Target a specific monitor output (if supported)")
	setCmd.Flags().StringVar(&bgColor, "bg-color", "", "Background hex color (e.g. #1e1e2e)")
	setCmd.Flags().BoolVar(&noSave, "no-save", false, "Apply for the current session without saving")
	setCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without applying")
	_ = setCmd.RegisterFlagCompletionFunc("mode", completeBackgroundMode)

	restoreCmd := &cobra.Command{
		Use:   "restore",
		Short: "Re-apply the saved desktop background",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, name, err := detect()
			if err != nil {
				return err
			}
			restorer, ok := b.(domain.BackgroundRestorer)
			if !ok {
				return fmt.Errorf("background tool %q does not support restore", name)
			}
			st, err := restorer.RestoreBackground()
			if err != nil {
				return err
			}
			st.Entries = cli.NonNilSlice(st.Entries)
			if env.JSONOutput {
				return env.EmitJSON(st)
			}
			return printBackgroundState(env, st, false)
		},
	}
	cli.MarkMutating(restoreCmd)

	cmd := &cobra.Command{
		Use:   domain.DomainBackground,
		Short: "Get, set, or restore the desktop background",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainBackground)
	_ = cmd.RegisterFlagCompletionFunc("backend", completeBackgroundBackend(env))
	cmd.AddCommand(getCmd, setCmd, restoreCmd)
	return cmd
}

func resolveImageFile(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("invalid argument: image path must not be empty")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	absPath, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", raw, err)
	}
	absPath = filepath.Clean(absPath)
	info, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("stat image %s: %w", absPath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("invalid argument: %s is a directory, not an image file", absPath)
	}
	return absPath, nil
}

func printBackgroundState(env *cli.Env, st domain.BackgroundState, dryRun bool) error {
	p := env.Palette(env.Stdout)
	prefix := ""
	if dryRun {
		prefix = p.Dim("[dry-run] ")
	}
	if len(st.Entries) == 0 {
		_, err := fmt.Fprintln(env.Stdout, prefix+"no background configured")
		return err
	}
	if len(st.Entries) == 1 {
		e := st.Entries[0]
		var parts []string
		if e.Output != "" {
			parts = append(parts, "output="+e.Output)
		}
		if e.Path != "" {
			parts = append(parts, "path="+e.Path)
		}
		if e.Mode != "" {
			parts = append(parts, "mode="+string(e.Mode))
		}
		if e.Color != "" {
			parts = append(parts, "bg-color="+e.Color)
		}
		_, err := fmt.Fprintf(env.Stdout, "%s%s\n", prefix, strings.Join(parts, " "))
		return err
	}
	rows := make([][]string, 0, len(st.Entries))
	for _, e := range st.Entries {
		out := e.Output
		if out == "" {
			out = "*"
		}
		rows = append(rows, []string{out, string(e.Mode), e.Path, e.Color})
	}
	if prefix != "" {
		if _, err := fmt.Fprint(env.Stdout, prefix); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table([]string{"OUTPUT", "MODE", "PATH", "COLOR"}, rows, cli.TableOpts(env.Stdout, term.NoWrap(0, 1, 3))...))
	return err
}
