package display

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the display command tree.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "display",
		Short: "Manage monitors, profiles, and brightness",
	}
	cmd.AddCommand(
		newStatusCmd(env),
		newMonitorCmd(env),
		newLayoutCmd(env),
		newProfileCmd(env),
		newBrightnessCmd(env),
	)
	return cmd
}

func newStatusCmd(env *cli.Env) *cobra.Command {
	var displayOverride string
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show connected monitors and active profile",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Display.Detect(env.OverrideFor("display", displayOverride))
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
			env.PrintWarnings(st.Warnings)
			p := env.Palette(env.Stdout)
			var rows [][]string
			for _, o := range st.Outputs {
				if !o.Connected {
					continue
				}
				prim := ""
				if o.Primary {
					prim = p.OK("primary")
				}
				rows = append(rows, []string{o.Name, o.Resolution, o.Refresh, prim})
			}
			if len(rows) > 0 {
				fmt.Fprintln(env.Stdout, p.Table([]string{"MONITOR", "RESOLUTION", "REFRESH", "ROLE"}, rows, cli.TableOpts(env.Stdout)...))
			}
			if st.ActiveProfile != "" {
				fmt.Fprintf(env.Stdout, "profile: %s\n", st.ActiveProfile)
			}
			return nil
		},
	}
	cli.AddLocalBackendFlag(statusCmd, &displayOverride, "display")
	return statusCmd
}
