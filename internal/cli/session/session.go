package session

import (
	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the session command tree.
func New(env *cli.Env) *cobra.Command {
	var override string
	cmd := &cobra.Command{
		Use:   domain.DomainSession,
		Short: "Manage automatic screen sleep and screensaver",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainSession)

	detect := func() (domain.Session, error) {
		b, _, err := env.Session.Detect(env.OverrideFor(domain.DomainSession, override))
		if err != nil {
			return nil, err
		}
		return b, nil
	}

	cmd.AddCommand(
		newScreenOffCmd(env, detect),
		newIdleCmd(env, detect),
		newSleepCmd(env, detect),
		newScreenSaverCmd(env, detect),
	)
	return cmd
}
