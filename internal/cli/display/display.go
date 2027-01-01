package display

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the display command tree.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "display",
		Short: "Adjust screen brightness",
	}
	cmd.AddCommand(newBrightnessCmd(env))
	return cmd
}
