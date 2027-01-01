package personalization

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
)

const useGet = "get"

// New builds the personalization command group.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "personalization",
		Short: "Customize desktop background, cursor and color scheme",
	}
	cmd.AddCommand(
		newBackgroundCmd(env),
		newColorSchemeCmd(env),
		newCursorCmd(env),
	)
	return cmd
}
