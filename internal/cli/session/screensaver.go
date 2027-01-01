package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newScreenSaverCmd(env *cli.Env) *cobra.Command {
	var override string
	detect := func() (domain.Session, error) {
		b, _, err := env.Session.Detect(env.OverrideFor(domain.DomainSession, override))
		return b, err
	}

	printScreenSaver := func(st domain.SessionState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		if _, err := fmt.Fprintf(env.Stdout, "screensaver: %s\n", formatScreenSaverSummary(st, env.Palette(env.Stdout))); err != nil {
			return err
		}
		env.PrintWarnings(st.Warnings)
		return nil
	}

	cmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "screensaver",
		Short:   "Manage the screensaver and its timeout",
		GetDesc: "Show screensaver state and timeout",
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

	cli.AddBackendFlag(cmd, &override, domain.DomainSession)

	cmd.AddCommand(cli.MarkMutating(&cobra.Command{
		Use:   "set <duration>",
		Short: "Set screensaver timeout (e.g. 10m, 300, or 0/off/never to disable)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			secs, err := parseTimeoutSec(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.SetScreenSaverTimeout(secs)
			if err != nil {
				return err
			}
			return printScreenSaver(st)
		},
	}))

	return cmd
}
