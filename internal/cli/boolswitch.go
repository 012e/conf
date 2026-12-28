package cli

import "github.com/spf13/cobra"

// BoolSwitchSpec defines a standard get/on/off/toggle command group.
type BoolSwitchSpec struct {
	Use     string
	Short   string
	GetDesc string
	OnDesc  string
	OffDesc string
	TogDesc string
	Get     func() error
	Set     func(mode string) error
}

// NewBoolSwitchCmd builds a Cobra command with get, on, off, and toggle subcommands.
func NewBoolSwitchCmd(spec BoolSwitchSpec) *cobra.Command {
	cmd := &cobra.Command{
		Use:   spec.Use,
		Short: spec.Short,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: spec.GetDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.Get()
			},
		},
		MarkMutating(&cobra.Command{
			Use:   "on",
			Short: spec.OnDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.Set("on")
			},
		}),
		MarkMutating(&cobra.Command{
			Use:   "off",
			Short: spec.OffDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.Set("off")
			},
		}),
		MarkMutating(&cobra.Command{
			Use:   "toggle",
			Short: spec.TogDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.Set("toggle")
			},
		}),
	)
	return cmd
}
