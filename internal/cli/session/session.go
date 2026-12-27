package session

import (
	"fmt"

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
		newStatusCmd(env, detect),
		newSleepCmd(env, detect),
		newScreenSaverCmd(env, detect),
	)
	return cmd
}

func newStatusCmd(env *cli.Env, detect func() (domain.Session, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show screen sleep and screensaver status",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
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
			p := env.Palette(env.Stdout)
			sleepStr := p.Warn("off")
			if st.Enabled {
				sleepStr = p.OK("on")
			}
			ssStr := p.Warn("off")
			if st.ScreenSaver {
				ssStr = p.OK("on")
			}
			fmt.Fprintf(env.Stdout, "screen sleep: %s (off=%ds)  screensaver: %s\n", sleepStr, st.OffSec, ssStr)
			return nil
		},
	}
}
