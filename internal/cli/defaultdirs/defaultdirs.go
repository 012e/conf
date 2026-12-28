package defaultdirs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

type setResult struct {
	Name     string `json:"name"`
	Key      string `json:"key"`
	Path     string `json:"path"`
	Created  bool   `json:"created"`
	Exists   bool   `json:"exists"`
	Disabled bool   `json:"disabled,omitempty"`
	DryRun   bool   `json:"dry_run"`
}

type unsetResult struct {
	Name    string `json:"name"`
	Key     string `json:"key"`
	Removed bool   `json:"removed"`
	DryRun  bool   `json:"dry_run"`
}

// New builds the default-dirs command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.DefaultDirs, string, error) {
		if env.DefaultDirs == nil {
			return nil, "", fmt.Errorf("default-dirs backend registry is not initialized")
		}
		ov := env.OverrideFor(env.DefaultDirs.Domain(), override)
		if ov == "" && env.DefaultDirs.Domain() != domain.DomainDefaultDirs {
			ov = env.OverrideFor(domain.DomainDefaultDirs, "")
		}
		if ov == "" && env.DefaultDirs.Domain() != config.AliasDefaultDirs {
			ov = env.OverrideFor(config.AliasDefaultDirs, "")
		}
		return env.DefaultDirs.Detect(ov)
	}

	detectManager := func(action string) (domain.DefaultDirs, domain.DefaultDirsManager, error) {
		b, name, err := detect()
		if err != nil {
			return nil, nil, err
		}
		mgr, ok := b.(domain.DefaultDirsManager)
		if !ok {
			return nil, nil, fmt.Errorf("default-dirs backend %q does not support %s (try --backend user-dirs)", name, action)
		}
		return b, mgr, nil
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all XDG user directories",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := detect()
			if err != nil {
				return err
			}
			dirs, err := b.List()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(dirs))
			}
			return printDirsTable(env, dirs)
		},
	}

	getCmd := &cobra.Command{
		Use:               "get <dir>",
		Short:             "Get the path for an XDG user directory",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeDirKey,
		RunE: func(_ *cobra.Command, args []string) error {
			spec, err := resolveDirKey(env, args[0])
			if err != nil {
				return err
			}
			b, _, err := detect()
			if err != nil {
				return err
			}
			d, err := b.Get(spec.Key)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(d)
			}
			_, err = fmt.Fprintln(env.Stdout, d.Path)
			return err
		},
	}

	var setMkdir bool
	var setDryRun bool
	setCmd := &cobra.Command{
		Use:               "set <dir> <path>",
		Short:             "Set the path for an XDG user directory",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSet,
		RunE: func(_ *cobra.Command, args []string) error {
			spec, err := resolveDirKey(env, args[0])
			if err != nil {
				return err
			}
			absPath, isDirExisting, err := resolveTargetPath(args[1])
			if err != nil {
				return err
			}
			b, _, err := detect()
			if err != nil {
				return err
			}

			created := false
			exists := isDirExisting
			if !exists && setMkdir {
				if !setDryRun {
					if err := os.MkdirAll(absPath, 0o755); err != nil {
						return fmt.Errorf("create directory %s: %w", absPath, err)
					}
					created = true
					exists = true
				}
			}

			if !setDryRun {
				if err := b.Set(spec.Key, absPath); err != nil {
					return err
				}
			}

			home, _ := os.UserHomeDir()
			disabled := home != "" && absPath == filepath.Clean(home)

			if env.JSONOutput {
				return env.EmitJSON(setResult{
					Name:     spec.Name,
					Key:      spec.Key,
					Path:     absPath,
					Created:  created,
					Exists:   exists,
					Disabled: disabled,
					DryRun:   setDryRun,
				})
			}

			if !exists && !setMkdir && !disabled {
				env.PrintWarnings([]string{fmt.Sprintf("directory %s does not exist (pass --mkdir to create it)", absPath)})
			}
			p := env.Palette(env.Stdout)
			prefix := ""
			if setDryRun {
				prefix = p.Dim("[dry-run] ")
			}
			if disabled {
				_, err = fmt.Fprintf(env.Stdout, "%s%s -> %s %s\n", prefix, p.AccentBold(spec.Name), absPath, p.Warn("(disabled)"))
				return err
			}
			_, err = fmt.Fprintf(env.Stdout, "%s%s -> %s\n", prefix, p.AccentBold(spec.Name), absPath)
			return err
		},
	}
	cli.MarkMutating(setCmd)
	setCmd.Flags().BoolVar(&setMkdir, "mkdir", false, "Create the target directory if it does not exist")
	setCmd.Flags().BoolVar(&setDryRun, "dry-run", false, "Preview changes without writing")

	var unsetDryRun bool
	unsetCmd := &cobra.Command{
		Use:               "unset <dir>",
		Short:             "Remove an XDG user directory override from user-dirs.dirs",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUnset(detect),
		RunE: func(_ *cobra.Command, args []string) error {
			spec, err := resolveDirKey(env, args[0])
			if err != nil {
				return err
			}
			_, mgr, err := detectManager("unset")
			if err != nil {
				return err
			}

			var removed bool
			if unsetDryRun {
				keys, err := mgr.ConfiguredKeys()
				if err != nil {
					return err
				}
				removed = slices.Contains(keys, spec.Key)
			} else {
				removed, err = mgr.Unset(spec.Key)
				if err != nil {
					return err
				}
			}

			if env.JSONOutput {
				return env.EmitJSON(unsetResult{
					Name:    spec.Name,
					Key:     spec.Key,
					Removed: removed,
					DryRun:  unsetDryRun,
				})
			}

			p := env.Palette(env.Stdout)
			prefix := ""
			if unsetDryRun {
				prefix = p.Dim("[dry-run] ")
			}
			if !removed {
				_, err = fmt.Fprintf(env.Stdout, "%s%s is not configured in user-dirs.dirs\n", prefix, spec.Name)
				return err
			}
			_, err = fmt.Fprintf(env.Stdout, "%sremoved %s\n", prefix, p.AccentBold(spec.Name))
			return err
		},
	}
	cli.MarkMutating(unsetCmd)
	unsetCmd.Flags().BoolVar(&unsetDryRun, "dry-run", false, "Preview changes without writing")

	cmd := &cobra.Command{
		Use:   domain.DomainDefaultDirs,
		Short: "Manage default XDG user directories",
		Long:  "Inspect and configure XDG user directories (desktop, download, documents, music, pictures, videos, templates, publicshare).",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainDefaultDirs)
	_ = cmd.RegisterFlagCompletionFunc("backend", completeBackend(env))
	cmd.AddCommand(listCmd, getCmd, setCmd, unsetCmd)
	return cmd
}

func resolveTargetPath(raw string) (absPath string, existsDir bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, errors.New("directory path must not be empty")
	}

	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", false, fmt.Errorf("resolve user home directory: %w", homeErr)
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}

	absPath, err = filepath.Abs(trimmed)
	if err != nil {
		return "", false, fmt.Errorf("resolve path %q: %w", raw, err)
	}
	absPath = filepath.Clean(absPath)

	info, statErr := os.Stat(absPath)
	if statErr == nil {
		if !info.IsDir() {
			return "", false, fmt.Errorf("%s exists and is not a directory", absPath)
		}
		return absPath, true, nil
	}
	if !errors.Is(statErr, os.ErrNotExist) {
		return "", false, fmt.Errorf("stat %s: %w", absPath, statErr)
	}
	return absPath, false, nil
}

func shortenHome(path, home string) string {
	if home == "" {
		return path
	}
	cleanHome := filepath.Clean(home)
	cleanPath := filepath.Clean(path)
	if cleanPath == cleanHome {
		return "~"
	}
	if strings.HasPrefix(cleanPath, cleanHome+string(os.PathSeparator)) {
		return "~" + cleanPath[len(cleanHome):]
	}
	return path
}

func printDirsTable(env *cli.Env, dirs []domain.UserDir) error {
	p := env.Palette(env.Stdout)
	home, _ := os.UserHomeDir()
	rows := make([][]string, 0, len(dirs))
	for _, d := range dirs {
		spec := specForKey(d.Key)
		var status string
		switch {
		case d.Disabled && d.Source != "default":
			status = p.Warn("disabled")
		case d.Disabled && d.Source == "default":
			status = p.Dim("unset")
		case d.Exists:
			status = p.OK("ok")
		default:
			status = p.Warn("missing")
		}
		rows = append(rows, []string{
			spec.Name,
			shortenHome(d.Path, home),
			status,
			shortenHome(d.Source, home),
		})
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table([]string{"DIR", "PATH", "STATUS", "SOURCE"}, rows, cli.TableOpts(env.Stdout, term.NoWrap(0, 2))...))
	return err
}
