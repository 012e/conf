package power

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/term"
)

// New builds the power command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	formatProfile := func(p term.Palette, prof string) string {
		switch prof {
		case "performance":
			return p.Warn(prof)
		case "power-saver":
			return p.OK(prof)
		default:
			return prof
		}
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := env.Power.Detect(env.OverrideFor("power", override))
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
		env.PrintWarnings(st.Warnings)
		p := env.Palette(env.Stdout)
		fmt.Fprintf(env.Stdout, "%s  (available: %s)\n", formatProfile(p, st.Profile), strings.Join(st.Profiles, ", "))
		return nil
	}

	profileCmd := &cobra.Command{
		Use:   "profile",
		Short: "List, get, or set the power profile",
	}
	profileCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List available power profiles",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := env.Power.Detect(env.OverrideFor("power", override))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(st.Profiles)
				}
				env.PrintWarnings(st.Warnings)
				p := env.Palette(env.Stdout)
				for _, prof := range st.Profiles {
					if prof == st.Profile {
						fmt.Fprintf(env.Stdout, "%s %s\n", p.OKBold("*"), formatProfile(p, prof))
					} else {
						fmt.Fprintf(env.Stdout, "  %s\n", formatProfile(p, prof))
					}
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "get",
			Short: "Get active power profile",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := env.Power.Detect(env.OverrideFor("power", override))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{"profile": st.Profile})
				}
				env.PrintWarnings(st.Warnings)
				fmt.Fprintln(env.Stdout, formatProfile(env.Palette(env.Stdout), st.Profile))
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <name>",
			Short: "Set active power profile",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := env.Power.Detect(env.OverrideFor("power", override))
				if err != nil {
					return err
				}
				cur, err := b.SetProfile(args[0])
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{"profile": cur})
				}
				fmt.Fprintln(env.Stdout, formatProfile(env.Palette(env.Stdout), cur))
				return nil
			},
		},
	)

	cmd := &cobra.Command{
		Use:   "power",
		Short: "Switch between power profiles",
	}
	cli.AddBackendFlag(cmd, &override, "power")
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show active and available power profiles", Args: cobra.NoArgs, RunE: statusRun},
		profileCmd,
	)
	return cmd
}
