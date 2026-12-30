package app

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
)

type configInitResult struct {
	Created   string `json:"created"`
	Overwrite bool   `json:"overwrite,omitempty"`
	DryRun    bool   `json:"dry_run"`
}

func formatEffectiveConfigTOML(cfg *config.Config) string {
	if cfg == nil {
		cfg = config.Default()
	}
	var b strings.Builder
	writeSection := func(name string, m map[string]string) {
		if len(m) == 0 {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s]\n", name)
		for _, k := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(&b, "%s = %s\n", k, strconv.Quote(m[k]))
		}
	}

	writeSection("backends", cfg.Backends)
	writeSection("defaults", cfg.Defaults)
	for _, scope := range slices.Sorted(maps.Keys(cfg.Aliases)) {
		writeSection("aliases."+scope, cfg.Aliases[scope])
	}

	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	b.WriteString("[audit]\n")
	fmt.Fprintf(&b, "enabled = %t\n", cfg.Audit.Enabled)
	if cfg.Audit.Path != "" {
		fmt.Fprintf(&b, "path = %s\n", strconv.Quote(cfg.Audit.Path))
	}
	fmt.Fprintf(&b, "include_reads = %t\n", cfg.Audit.IncludeReads)
	fmt.Fprintf(&b, "max_entries = %d\n", cfg.Audit.MaxEntries)
	return b.String()
}

func (a *App) newConfigCmd() *cobra.Command {
	pathCmd := &cobra.Command{
		Use:         pathKey,
		Short:       "Print active config file path",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: annotationTrue},
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.JSONOutput {
				return a.EmitJSON(map[string]string{pathKey: a.ConfigPath})
			}
			_, err := fmt.Fprintln(a.Stdout, a.ConfigPath)
			return err
		},
	}

	var showRaw bool
	showCmd := &cobra.Command{
		Use:         "show",
		Short:       "Show effective merged configuration (use --raw for raw file contents)",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: annotationTrue},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showRaw {
				data, err := os.ReadFile(a.ConfigPath)
				if err != nil {
					return fmt.Errorf("read %s: %w (run `conf config init` to create one)", a.ConfigPath, err)
				}
				if a.JSONOutput {
					return a.EmitJSON(map[string]string{pathKey: a.ConfigPath, "raw": string(data)})
				}
				_, err = a.Stdout.Write(data)
				return err
			}
			cfg := a.Config
			if a.autoLoadConfig {
				if len(a.RegisteredDomains()) == 0 {
					a.registerBackends()
				}
				var err error
				cfg, err = config.LoadWithOptions(a.ConfigPath, config.LoadOptions{
					Domains:     a.RegisteredDomains(),
					RequireFile: cmd.Root().PersistentFlags().Changed("config"),
				})
				if err != nil {
					return err
				}
			}
			if a.JSONOutput {
				return a.EmitJSON(cfg)
			}
			_, err := fmt.Fprint(a.Stdout, formatEffectiveConfigTOML(cfg))
			return err
		},
	}
	showCmd.Flags().BoolVar(&showRaw, "raw", false, "Print raw config file contents without parsing or merging")

	var initForce, initDryRun bool
	initCmd := cli.MarkMutating(&cobra.Command{
		Use:         "init",
		Short:       "Create a starter config.toml template",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: annotationTrue},
		RunE: func(_ *cobra.Command, _ []string) error {
			var exists bool
			if _, err := os.Stat(a.ConfigPath); err == nil {
				if !initForce {
					return fmt.Errorf("config already exists at %s (pass --force to overwrite)", a.ConfigPath)
				}
				exists = true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if initDryRun {
				if a.JSONOutput {
					return a.EmitJSON(configInitResult{Created: a.ConfigPath, Overwrite: exists, DryRun: true})
				}
				verb := "would create"
				if exists {
					verb = "would overwrite"
				}
				_, err := fmt.Fprintf(a.Stdout, "%s %s\n", verb, a.ConfigPath)
				return err
			}
			if err := os.MkdirAll(filepath.Dir(a.ConfigPath), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(a.ConfigPath, []byte(config.Template()), 0o644); err != nil {
				return err
			}
			if a.JSONOutput {
				return a.EmitJSON(configInitResult{Created: a.ConfigPath, Overwrite: exists, DryRun: false})
			}
			verb := "created"
			if exists {
				verb = "overwrote"
			}
			_, err := fmt.Fprintf(a.Stdout, "%s %s\n", verb, a.ConfigPath)
			return err
		},
	})
	initCmd.Flags().BoolVar(&initForce, "force", false, "Overwrite an existing config file")
	initCmd.Flags().BoolVar(&initDryRun, "dry-run", false, "Preview without writing the config file")

	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect or initialize configuration",
	}
	cmd.AddCommand(showCmd, pathCmd, initCmd)
	return cmd
}
