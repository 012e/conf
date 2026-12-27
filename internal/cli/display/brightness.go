package display

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newBrightnessCmd(env *cli.Env) *cobra.Command {
	var brightnessOverride string
	brightnessCmd := &cobra.Command{
		Use:   "brightness",
		Short: "Get or set screen brightness",
	}
	cli.AddBackendFlag(brightnessCmd, &brightnessOverride, "backlight")

	printBrightness := func(br domain.BrightnessState) error {
		if env.JSONOutput {
			return env.EmitJSON(br)
		}
		_, err := fmt.Fprintf(env.Stdout, "%d%% (%d/%d %s)\n", br.Percent, br.Raw, br.Max, br.Device)
		return err
	}

	brightnessSetCmd := &cobra.Command{
		Use:   "set <value|+N%|-N%>",
		Short: "Set or adjust screen brightness (clamped to 1-100%)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, _, err := env.Backlight.Detect(env.OverrideFor("backlight", brightnessOverride))
			if err != nil {
				return err
			}
			br, err := b.SetBrightness(args[0])
			if err != nil {
				return err
			}
			return printBrightness(br)
		},
	}
	cli.AllowNegativeArgs(brightnessSetCmd)

	brightnessCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get current screen brightness",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := env.Backlight.Detect(env.OverrideFor("backlight", brightnessOverride))
				if err != nil {
					return err
				}
				br, err := b.GetBrightness()
				if err != nil {
					return err
				}
				return printBrightness(br)
			},
		},
		brightnessSetCmd,
	)

	return brightnessCmd
}
