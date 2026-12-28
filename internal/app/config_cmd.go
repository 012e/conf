package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
)

func (a *App) newConfigCmd() *cobra.Command {
	pathCmd := &cobra.Command{
		Use:         "path",
		Short:       "Print active config file path",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: "true"},
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.JSONOutput {
				return a.EmitJSON(map[string]string{"path": a.ConfigPath})
			}
			_, err := fmt.Fprintln(a.Stdout, a.ConfigPath)
			return err
		},
	}
	showCmd := &cobra.Command{
		Use:         "show",
		Short:       "Show raw config file contents (or merged effective config with --json)",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.JSONOutput {
				if !a.autoLoadConfig {
					return a.EmitJSON(a.Config)
				}
				if len(a.RegisteredDomains()) == 0 {
					a.registerBackends()
				}
				cfg, err := config.LoadWithOptions(a.ConfigPath, config.LoadOptions{
					Domains:     a.RegisteredDomains(),
					RequireFile: cmd.Root().PersistentFlags().Changed("config"),
				})
				if err != nil {
					return err
				}
				return a.EmitJSON(cfg)
			}
			data, err := os.ReadFile(a.ConfigPath)
			if err != nil {
				return fmt.Errorf("read %s: %w (run `conf config init` to create one)", a.ConfigPath, err)
			}
			_, err = a.Stdout.Write(data)
			return err
		},
	}
	initCmd := cli.MarkMutating(&cobra.Command{
		Use:         "init",
		Short:       "Create a starter config.toml template",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: "true"},
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := os.MkdirAll(filepath.Dir(a.ConfigPath), 0o755); err != nil {
				return err
			}
			if _, err := os.Stat(a.ConfigPath); err == nil {
				return fmt.Errorf("config already exists at %s", a.ConfigPath)
			}
			if err := os.WriteFile(a.ConfigPath, []byte(config.Template()), 0o644); err != nil {
				return err
			}
			if a.JSONOutput {
				return a.EmitJSON(map[string]string{"created": a.ConfigPath})
			}
			_, err := fmt.Fprintf(a.Stdout, "created %s\n", a.ConfigPath)
			return err
		},
	})
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect or initialize configuration",
	}
	cmd.AddCommand(showCmd, pathCmd, initCmd)
	return cmd
}
