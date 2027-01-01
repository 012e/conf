package personalization

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func newColorSchemeCmd(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.ColorScheme, error) {
		if env.ColorScheme == nil {
			return nil, errors.New("color scheme backend registry is not initialized")
		}
		b, _, err := env.ColorScheme.Detect(env.OverrideFor(domain.DomainColorScheme, override))
		return b, err
	}

	show := func(st domain.ColorSchemeState) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		env.PrintWarnings(st.Warnings)
		_, err := fmt.Fprintln(env.Stdout, st.Scheme)
		return err
	}

	getCmd := &cobra.Command{
		Use:   useGet,
		Short: "Show the preferred color scheme",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.GetColorScheme()
			if err != nil {
				return err
			}
			return show(st)
		},
	}

	setCmd := &cobra.Command{
		Use:               "set <dark|light|default>",
		Short:             "Prefer dark or light apps",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeColorScheme,
		RunE: func(_ *cobra.Command, args []string) error {
			pref, err := domain.ParseColorScheme(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.SetColorScheme(pref)
			if err != nil {
				return err
			}
			return show(st)
		},
	}
	cli.MarkMutating(setCmd)

	cmd := &cobra.Command{
		Use:   domain.DomainColorScheme,
		Short: "Show or change dark and light mode",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainColorScheme)
	_ = cmd.RegisterFlagCompletionFunc("backend", completeColorSchemeBackend(env))
	cmd.AddCommand(getCmd, setCmd)
	return cmd
}
