package personalization

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the personalization command group.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "personalization",
		Short: "Customize desktop background and cursor",
	}
	cmd.AddCommand(
		newBackgroundCmd(env),
		newCursorCmd(env),
	)
	return cmd
}
