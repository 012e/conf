package input

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newKeyboardCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Keyboard, error) {
		b, _, err := env.Keyboard.Detect(env.OverrideFor("keyboard", override))
		return b, err
	}

	printKB := func(st domain.KeyboardState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		fmt.Fprintf(env.Stdout, "layout=%s", st.Layout)
		if st.Variant != "" {
			fmt.Fprintf(env.Stdout, " variant=%s", st.Variant)
		}
		if st.Options != "" {
			fmt.Fprintf(env.Stdout, " options=%s", st.Options)
		}
		fmt.Fprintln(env.Stdout)
		return nil
	}

	layoutCmd := &cobra.Command{
		Use:   "layout",
		Short: "Get or set keyboard layout (e.g. us, fr, de)",
	}
	layoutCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get active keyboard layout and variant",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{"layout": st.Layout, "variant": st.Variant})
				}
				fmt.Fprintf(env.Stdout, "layout=%s", st.Layout)
				if st.Variant != "" {
					fmt.Fprintf(env.Stdout, " variant=%s", st.Variant)
				}
				fmt.Fprintln(env.Stdout)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <layout> [variant]",
			Short: "Set keyboard layout (e.g. us, fr, de)",
			Args:  cobra.RangeArgs(1, 2),
			RunE: func(_ *cobra.Command, args []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				variant := ""
				if len(args) == 2 {
					variant = args[1]
				}
				st, err := b.SetKeyboardLayout(args[0], variant)
				if err != nil {
					return err
				}
				return printKB(st)
			},
		},
	)

	optionsCmd := &cobra.Command{
		Use:   "options",
		Short: "Get or set keyboard options (e.g. ctrl:nocaps)",
	}
	optionsCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get active keyboard options",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.GetKeyboard()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{"options": st.Options})
				}
				fmt.Fprintln(env.Stdout, st.Options)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <opts>",
			Short: "Replace active keyboard options (e.g. ctrl:nocaps; clears existing)",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.SetKeyboardOptions(args[0])
				if err != nil {
					return err
				}
				return printKB(st)
			},
		},
		&cobra.Command{
			Use:   "clear",
			Short: "Clear all active keyboard options",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.SetKeyboardOptions("")
				if err != nil {
					return err
				}
				return printKB(st)
			},
		},
	)

	kbCmd := &cobra.Command{
		Use:   "keyboard",
		Short: "Check or change keyboard layout and options",
	}
	cli.AddBackendFlag(kbCmd, &override, "keyboard")
	kbCmd.AddCommand(
		layoutCmd,
		optionsCmd,
	)
	return kbCmd
}
