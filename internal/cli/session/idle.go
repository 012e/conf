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
		ss := p.Warn("off")
		if st.ScreenSaver {
			ss = p.OK("on")
		}
		if _, err := fmt.Fprintf(env.Stdout, "screen-off: %s\n", formatSleepSummary(st, p)); err != nil {
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "screensaver: %s\n", ss)
		return err
	}

	cmd := &cobra.Command{
		Use:   "idle",
		Short: "Configure idle timings for standby, suspend, and screen-off",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "get",
		Short: "Show current idle timings and screensaver state",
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
			return printIdle(st)
		},
	})

	var (
		standbyRaw string
		suspendRaw string
		offRaw     string
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "Set idle timeouts for standby, suspend, and/or screen-off (e.g. --standby 5m --off 15m)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			var timeouts domain.SleepTimeouts
			changed := false

			if c.Flags().Changed("standby") {
				v, err := parseTimeoutSec(standbyRaw)
				if err != nil {
					return err
				}
				timeouts.StandbySec = &v
				changed = true
			}
			if c.Flags().Changed("suspend") {
				v, err := parseTimeoutSec(suspendRaw)
				if err != nil {
					return err
				}
				timeouts.SuspendSec = &v
				changed = true
			}
			if c.Flags().Changed("off") {
				v, err := parseTimeoutSec(offRaw)
				if err != nil {
					return err
				}
				timeouts.OffSec = &v
				changed = true
			}
			if !changed {
				return fmt.Errorf("requires at least one of --standby, --suspend, or --off")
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
	setCmd.Flags().StringVar(&standbyRaw, "standby", "", "Time before standby (e.g. 5m, 300, 0 to disable)")
	setCmd.Flags().StringVar(&suspendRaw, "suspend", "", "Time before suspend (e.g. 10m, 600, 0 to disable)")
	setCmd.Flags().StringVar(&offRaw, "off", "", "Time before turning the screen off (e.g. 15m, 900, 0 to disable)")

	cmd.AddCommand(cli.MarkMutating(setCmd))
	return cmd
}
