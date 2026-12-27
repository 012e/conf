package net

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the net command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := env.Net.Detect(env.OverrideFor("net", override))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		rows := make([][]string, 0, len(st.Active))
		for _, c := range st.Active {
			rows = append(rows, []string{c.Name, c.Type, c.Device})
		}
		fmt.Fprintln(env.Stdout, p.Table([]string{"NAME", "TYPE", "DEVICE"}, rows, cli.TableOpts(env.Stdout)...))
		return nil
	}

	cmd := &cobra.Command{
		Use:   "net",
		Short: "Show active network connections",
	}
	cli.AddBackendFlag(cmd, &override, "net")
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show active connections", Args: cobra.NoArgs, RunE: statusRun},
	)
	return cmd
}
