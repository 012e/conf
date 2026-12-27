package display

import (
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
		newMonitorCmd(env),
		newLayoutCmd(env),
		newProfileCmd(env),
		newBrightnessCmd(env),
	)
	return cmd
}
