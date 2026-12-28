package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newIdleCmd(env *cli.Env, detect func() (domain.Session, error)) *cobra.Command {
	printIdle := func(st domain.SessionState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		if _, err := fmt.Fprintf(env.Stdout, "screen-sleep: %s\n", formatSleepSummary(st, p)); err != nil {
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "screensaver: %s\n", formatScreenSaverSummary(st, p))
		return err
	}

	cmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "idle",
		Short:   "Manage automatic screen sleep and idle timeouts",
		GetDesc: "Show current idle timeouts and screensaver state",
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
			return printIdle(st)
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
			return printIdle(st)
		},
	})

	var (
		standbyRaw string
		suspendRaw string
		offRaw     string
	)
	setCmd := &cobra.Command{
		Use:   "set [duration]",
		Short: "Set screen idle timeouts (e.g. 10m, or --standby 5m --suspend 10m --off 15m)",
		Long: "Set screen idle timeouts.\n\n" +
			"Passing a positional duration sets screen-off only and clears standby and suspend " +
			"(use 0, off, or never to disable).\n" +
			"Passing --standby, --suspend, and/or --off updates only the specified stages and preserves " +
			"the others (non-zero stages must satisfy standby <= suspend <= off).",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			standbyChanged := c.Flags().Changed("standby")
			suspendChanged := c.Flags().Changed("suspend")
			offChanged := c.Flags().Changed("off")
			anyFlagChanged := standbyChanged || suspendChanged || offChanged

			if len(args) == 1 && anyFlagChanged {
				return fmt.Errorf("invalid argument: cannot combine positional duration with --standby, --suspend, or --off")
			}
			if len(args) == 0 && !anyFlagChanged {
				return fmt.Errorf("requires at least one of a duration argument, --standby, --suspend, or --off")
			}

			var timeouts domain.SleepTimeouts
			if len(args) == 1 {
				secs, err := parseTimeoutSec(args[0])
				if err != nil {
					return err
				}
				zero := 0
				timeouts = domain.SleepTimeouts{
					StandbySec: &zero,
					SuspendSec: &zero,
					OffSec:     &secs,
				}
			} else {
				if standbyChanged {
					v, err := parseTimeoutSec(standbyRaw)
					if err != nil {
						return err
					}
					timeouts.StandbySec = &v
				}
				if suspendChanged {
					v, err := parseTimeoutSec(suspendRaw)
					if err != nil {
						return err
					}
					timeouts.SuspendSec = &v
				}
				if offChanged {
					v, err := parseTimeoutSec(offRaw)
					if err != nil {
						return err
					}
					timeouts.OffSec = &v
				}
			}

			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.SetSleepTimeouts(timeouts)
			if err != nil {
				return err
			}
			return printIdle(st)
		},
	}
	setCmd.Flags().StringVar(&standbyRaw, "standby", "", "Time before standby (e.g. 5m, 300, or 0/off/never to disable)")
	setCmd.Flags().StringVar(&suspendRaw, "suspend", "", "Time before screen suspend/sleep (e.g. 10m, 600, or 0/off/never to disable)")
	setCmd.Flags().StringVar(&offRaw, "off", "", "Time before turning the screen off (e.g. 15m, 900, or 0/off/never to disable)")

	cmd.AddCommand(cli.MarkMutating(setCmd))
	return cmd
}
