package display

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newBrightnessCmd(env *cli.Env) *cobra.Command {
	var brightnessOverride string
	detect := func() (domain.Backlight, error) {
		b, _, err := env.Backlight.Detect(env.OverrideFor(domain.DomainBacklight, brightnessOverride))
		return b, err
	}

	brightnessCmd := &cobra.Command{
		Use:   "brightness",
		Short: "Get, set, or adjust screen brightness",
	}
	cli.AddBackendFlag(brightnessCmd, &brightnessOverride, domain.DomainBacklight)

	printBrightness := func(br domain.BrightnessState) error {
		if env.JSONOutput {
			return env.EmitJSON(br)
		}
		_, err := fmt.Fprintf(env.Stdout, "%d%% (%d/%d %s)\n", br.Percent, br.Raw, br.Max, br.Device)
		return err
	}

	brightnessGetCmd := &cobra.Command{
		Use:   "get",
		Short: "Get current screen brightness",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			br, err := b.GetBrightness()
			if err != nil {
				return err
			}
			return printBrightness(br)
		},
	}

	brightnessSetCmd := &cobra.Command{
		Use:   "set <value>",
		Short: "Set screen brightness",
		Long:  "Set screen brightness to an absolute level (1-100%, e.g. 50, 50%, or 0.5 for 0.0-1.0 ratio).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pct, err := domain.ParseBrightness(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			br, err := b.SetBrightness(pct)
			if err != nil {
				return err
			}
			return printBrightness(br)
		},
	}

	brightnessUpCmd := &cobra.Command{
		Use:   "up <amount>",
		Short: "Increase screen brightness",
		Long:  "Increase screen brightness by a percentage step (e.g. 10 or 10%, clamped to 1-100%).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			step, err := domain.ParseBrightnessStep(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			br, err := b.AdjustBrightness(step)
			if err != nil {
				return err
			}
			return printBrightness(br)
		},
	}

	brightnessDownCmd := &cobra.Command{
		Use:   "down <amount>",
		Short: "Decrease screen brightness",
		Long:  "Decrease screen brightness by a percentage step (e.g. 10 or 10%, clamped to 1-100%).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			step, err := domain.ParseBrightnessStep(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			br, err := b.AdjustBrightness(-step)
			if err != nil {
				return err
			}
			return printBrightness(br)
		},
	}

	brightnessCmd.AddCommand(
		brightnessGetCmd,
		cli.MarkMutating(brightnessSetCmd),
		cli.MarkMutating(brightnessUpCmd),
		cli.MarkMutating(brightnessDownCmd),
	)

	return brightnessCmd
}
