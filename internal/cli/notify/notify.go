package notify

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the notify command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	printState := func(paused bool) error {
		p := env.Palette(env.Stdout)
		if paused {
			_, err := fmt.Fprintln(env.Stdout, p.Warn("paused"))
			return err
		}
		_, err := fmt.Fprintln(env.Stdout, p.OK("active"))
		return err
	}

	pauseCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "pause",
		Short:   "Pause, resume, or check notification pause state",
		GetDesc: "Show whether notifications are paused",
		OnDesc:  "Pause notifications",
		OffDesc: "Resume notifications",
		TogDesc: "Toggle notification pause state",
		Get: func() error {
			b, _, err := env.Notify.Detect(env.OverrideFor(domain.DomainNotify, override))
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
			b, _, err := env.Notify.Detect(env.OverrideFor(domain.DomainNotify, override))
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

	closeCmd := cli.MarkMutating(&cobra.Command{
		Use:   "close",
		Short: "Close all active notifications",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Notify.Detect(env.OverrideFor(domain.DomainNotify, override))
			if err != nil {
				return err
			}
			if err := b.CloseAll(); err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]bool{"closed_all": true})
			}
			_, err = fmt.Fprintln(env.Stdout, "closed all notifications")
			return err
		},
	})

	cmd := &cobra.Command{
		Use:   domain.DomainNotify,
		Short: "Pause, resume, or clear notifications",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainNotify)
	cmd.AddCommand(
		pauseCmd,
		closeCmd,
	)
	return cmd
}
