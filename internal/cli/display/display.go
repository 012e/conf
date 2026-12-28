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
	brightnessCmd := newBrightnessCmd(env)
	for _, sub := range brightnessCmd.Commands() {
		switch sub.Name() {
		case "set", "up", "down":
			cli.MarkMutating(sub)
		}
	}
	cmd.AddCommand(
		newMonitorCmd(env),
		newLayoutCmd(env),
		newProfileCmd(env),
		brightnessCmd,
	)
	return cmd
}
