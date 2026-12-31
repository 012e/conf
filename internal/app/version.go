package app

import (
	"fmt"

	"github.com/spf13/cobra"
)

func (a *App) newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Short:       "Print conf version",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipConfigAnnotation: annotationTrue},
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.JSONOutput {
				return a.EmitJSON(map[string]string{"version": Version})
			}
			_, err := fmt.Fprintf(a.Stdout, "conf %s\n", Version)
			return err
		},
	}
}
