package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newScreenSaverCmd(env *cli.Env, detect func() (domain.Session, error)) *cobra.Command {
	printScreenSaver := func(st domain.SessionState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		if st.ScreenSaver {
			_, err := fmt.Fprintf(env.Stdout, "screensaver: %s\n", p.OK("on"))
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "screensaver: %s\n", p.Warn("off"))
		return err
	}

	return cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "screensaver",
		Short:   "Turn the screensaver on or off",
		GetDesc: "Show whether the screensaver is enabled",
		OnDesc:  "Turn the screensaver on",
		OffDesc: "Turn the screensaver off",
		TogDesc: "Toggle the screensaver",
		Get: func() error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printScreenSaver(st)
		},
		Set: func(mode string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.SetScreenSaver(mode)
			if err != nil {
				return err
			}
			return printScreenSaver(st)
		},
	})
}
