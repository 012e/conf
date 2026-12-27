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
		Use:   "session",
		Short: "Manage automatic screen sleep and screensaver",
	}
	cli.AddBackendFlag(cmd, &override, "session")

	detect := func() (domain.Session, error) {
		b, _, err := env.Session.Detect(env.OverrideFor("session", override))
		if err != nil {
			return nil, err
		}
		return b, nil
	}

	cmd.AddCommand(
		newSleepCmd(env, detect),
		newScreenSaverCmd(env, detect),
	)
	return cmd
}
