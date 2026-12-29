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
		if env.JSONOutput {
			return env.EmitJSON(map[string]bool{"paused": paused})
		}
		p := env.Palette(env.Stdout)
		if paused {
			_, err := fmt.Fprintln(env.Stdout, p.Warn("paused"))
			return err
		}
		_, err := fmt.Fprintln(env.Stdout, p.OK("active"))
		return err
	}

	setPaused := func(mode string) error {
		b, _, err := env.Notify.Detect(env.OverrideFor(domain.DomainNotify, override))
		if err != nil {
			return err
		}
		paused, err := b.SetPaused(mode)
		if err != nil {
			return err
		}
		return printState(paused)
	}

	getCmd := &cobra.Command{
		Use:   "get",
		Short: "Show whether notifications are paused",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, _, err := env.Notify.Detect(env.OverrideFor(domain.DomainNotify, override))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printState(st.Paused)
		},
	}

	pauseCmd := cli.MarkMutating(&cobra.Command{
		Use:   "pause",
		Short: "Pause notifications",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return setPaused("on")
		},
	})

	resumeCmd := cli.MarkMutating(&cobra.Command{
		Use:   "resume",
		Short: "Resume notifications",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return setPaused("off")
		},
	})

	toggleCmd := cli.MarkMutating(&cobra.Command{
		Use:   "toggle",
		Short: "Toggle notification pause state",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return setPaused("toggle")
		},
	})

	clearCmd := cli.MarkMutating(&cobra.Command{
		Use:   "clear",
		Short: "Clear all active notifications",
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
				return env.EmitJSON(map[string]bool{"cleared": true})
			}
			_, err = fmt.Fprintln(env.Stdout, "cleared all notifications")
			return err
		},
	})

	cmd := &cobra.Command{
		Use:   domain.DomainNotify,
		Short: "Pause, resume, or clear notifications",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainNotify)
	cmd.AddCommand(
		getCmd,
		pauseCmd,
		resumeCmd,
		toggleCmd,
		clearCmd,
	)
	return cmd
}
