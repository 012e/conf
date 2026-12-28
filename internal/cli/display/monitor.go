package display

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newMonitorCmd(env *cli.Env) *cobra.Command {
	var monitorOverride string
	monitorCmd := &cobra.Command{
		Use:   "monitor",
		Short: "Inspect connected and disconnected monitors",
	}
	cli.AddBackendFlag(monitorCmd, &monitorOverride, domain.DomainDisplay)

	monitorCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List connected and disconnected monitors",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Display.Detect(env.OverrideFor(domain.DomainDisplay, monitorOverride))
			if err != nil {
				return err
			}
			outs, err := b.ListOutputs()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(cli.NonNilSlice(outs))
			}
			p := env.Palette(env.Stdout)
			rows := make([][]string, 0, len(outs))
			for _, o := range outs {
				state := "disconnected"
				res := "-"
				ref := "-"
				if o.Connected {
					state = p.OK("connected")
					if o.Resolution != "" {
						res = o.Resolution
					}
					if o.Refresh != "" {
						ref = o.Refresh
					}
				}
				rows = append(rows, []string{o.Name, state, res, ref})
			}
			_, err = fmt.Fprintln(env.Stdout, p.Table([]string{"MONITOR", "STATUS", "RESOLUTION", "REFRESH"}, rows, cli.TableOpts(env.Stdout)...))
			return err
		},
	})

	return monitorCmd
}
