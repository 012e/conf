package notify

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
)

// New builds the notify command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	printState := func(paused bool) error {
		p := env.Palette(env.Stdout)
		if paused {
			fmt.Fprintln(env.Stdout, p.Warn("paused"))
		} else {
			fmt.Fprintln(env.Stdout, p.OK("active"))
		}
		return nil
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := env.Notify.Detect(env.OverrideFor("notify", override))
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
		return printState(st.Paused)
	}

	pauseCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "pause",
		Short:   "Pause, resume, or check notification pause state",
		GetDesc: "Show whether notifications are paused",
		OnDesc:  "Pause notifications",
		OffDesc: "Resume notifications",
		TogDesc: "Toggle notification pause state",
		Get: func() error {
			b, _, err := env.Notify.Detect(env.OverrideFor("notify", override))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]bool{"paused": st.Paused})
			}
			return printState(st.Paused)
		},
		Set: func(mode string) error {
			b, _, err := env.Notify.Detect(env.OverrideFor("notify", override))
			if err != nil {
				return err
			}
			paused, err := b.SetPaused(mode)
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]bool{"paused": paused})
			}
			return printState(paused)
		},
	})

	closeCmd := &cobra.Command{
		Use:   "close",
		Short: "Close all active notifications",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Notify.Detect(env.OverrideFor("notify", override))
			if err != nil {
				return err
			}
			if err := b.CloseAll(); err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]bool{"closed_all": true})
			}
			fmt.Fprintln(env.Stdout, "closed all notifications")
			return nil
		},
	}

	cmd := &cobra.Command{
		Use:   "notify",
		Short: "Pause, resume, or clear notifications",
	}
	cli.AddBackendFlag(cmd, &override, "notify")
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show whether notifications are paused", Args: cobra.NoArgs, RunE: statusRun},
		pauseCmd,
		closeCmd,
	)
	return cmd
}
