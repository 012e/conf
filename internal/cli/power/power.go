package power

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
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

	const profileKey = "profile"

	profileCmd := &cobra.Command{
		Use:   profileKey,
		Short: "List, get, or set the power profile",
	}
	cli.AddBackendFlag(profileCmd, &override, domain.DomainPower)
	profileCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List available power profiles",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := env.Power.Detect(env.OverrideFor(domain.DomainPower, override))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if len(st.Profiles) == 0 && len(st.Warnings) > 0 {
					return errors.New(strings.Join(st.Warnings, "; "))
				}
				if env.JSONOutput {
					return env.EmitJSON(cli.NonNilSlice(st.Profiles))
				}
				env.PrintWarnings(st.Warnings)
				p := env.Palette(env.Stdout)
				for _, prof := range st.Profiles {
					if prof == st.Profile {
						if _, err := fmt.Fprintf(env.Stdout, "%s %s\n", p.OKBold("*"), formatProfile(p, prof)); err != nil {
							return err
						}
					} else {
						if _, err := fmt.Fprintf(env.Stdout, "  %s\n", formatProfile(p, prof)); err != nil {
							return err
						}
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
				b, _, err := env.Power.Detect(env.OverrideFor(domain.DomainPower, override))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{profileKey: st.Profile})
				}
				env.PrintWarnings(st.Warnings)
				_, err = fmt.Fprintln(env.Stdout, formatProfile(env.Palette(env.Stdout), st.Profile))
				return err
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:   "set <name>",
			Short: "Set active power profile",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := env.Power.Detect(env.OverrideFor(domain.DomainPower, override))
				if err != nil {
					return err
				}
				cur, err := b.SetProfile(args[0])
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]string{profileKey: cur})
				}
				_, err = fmt.Fprintln(env.Stdout, formatProfile(env.Palette(env.Stdout), cur))
				return err
			},
		}),
	)

	cmd := &cobra.Command{
		Use:   domain.DomainPower,
		Short: "Manage power profiles and battery status",
	}
	cmd.AddCommand(
		profileCmd,
		newBatteryCmd(env),
	)
	return cmd
}
