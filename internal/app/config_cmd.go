package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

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
			fmt.Fprintln(a.Stdout, a.ConfigPath)
			return nil
		},
	}
	showCmd := &cobra.Command{
		Use:   "show",
		Short: "Show raw config file contents (or merged effective config with --json)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.JSONOutput {
				return a.EmitJSON(a.Config)
			}
			data, err := os.ReadFile(a.ConfigPath)
			if err != nil {
				return fmt.Errorf("read %s: %w (run `conf config init` to create one)", a.ConfigPath, err)
			}
			_, err = a.Stdout.Write(data)
			return err
		},
	}
	initCmd := &cobra.Command{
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
			fmt.Fprintf(a.Stdout, "created %s\n", a.ConfigPath)
			return nil
		},
	}
	cmd := &cobra.Command{
		Use:         "config",
		Short:       "Inspect or initialize configuration",
		Annotations: map[string]string{skipConfigAnnotation: "true"},
	}
	cmd.AddCommand(pathCmd, showCmd, initCmd)
	return cmd
}
