package input

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the input command group.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "input",
		Short: "Manage pointer devices, touchpad, and keyboard settings",
	}
	cmd.AddCommand(
		newPointerCmd(env),
		newKeyboardCmd(env),
	)
	return cmd
}
