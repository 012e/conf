package session

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the session command tree.
func New(env *cli.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   domain.DomainSession,
		Short: "Manage screen-off, sleep, and screensaver timeouts",
	}
	cmd.AddCommand(
		newIdleCmd(env),
		newScreenSaverCmd(env),
	)
	return cmd
}
