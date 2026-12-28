package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newScreenOffCmd(env *cli.Env, detect func() (domain.Session, error)) *cobra.Command {
	printScreenOff := func(st domain.SessionState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		_, err := fmt.Fprintf(env.Stdout, "screen-off: %s\n", formatSleepSummary(st, env.Palette(env.Stdout)))
		return err
	}

	cmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "screen-off",
		Short:   "Turn automatic screen power-off on, off, or set its timeout",
		GetDesc: "Show whether automatic screen power-off is enabled and its timeout",
		OnDesc:  "Turn automatic screen power-off on",
		OffDesc: "Turn automatic screen power-off off",
		TogDesc: "Toggle automatic screen power-off",
		Get: func() error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printScreenOff(st)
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
			return printScreenOff(st)
		},
	})

	cmd.AddCommand(cli.MarkMutating(&cobra.Command{
		Use:   "set <duration>",
		Short: "Set time before turning the screen off (e.g. 10m, 300, 0 to disable)",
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
			zero := 0
			st, err := b.SetSleepTimeouts(domain.SleepTimeouts{
				StandbySec: &zero,
				SuspendSec: &zero,
				OffSec:     &secs,
			})
			if err != nil {
				return err
			}
			return printScreenOff(st)
		},
	}))

	return cmd
}
