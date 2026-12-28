package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newSleepCmd(env *cli.Env, detect func() (domain.Session, error)) *cobra.Command {
	printSleep := func(st domain.SessionState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		if st.Enabled {
			_, err := fmt.Fprintf(env.Stdout, "screen sleep: %s (standby=%ds suspend=%ds off=%ds)\n", p.OK("on"), st.StandbySec, st.SuspendSec, st.OffSec)
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "screen sleep: %s\n", p.Warn("off"))
		return err
	}

	return cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "sleep",
		Short:   "Turn automatic screen sleep on or off",
		GetDesc: "Show whether automatic screen sleep is enabled",
		OnDesc:  "Turn automatic screen sleep on",
		OffDesc: "Turn automatic screen sleep off",
		TogDesc: "Toggle automatic screen sleep",
		Get: func() error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printSleep(st)
		},
		Set: func(mode string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.SetSleep(mode)
			if err != nil {
				return err
			}
			return printSleep(st)
		},
	})
}
