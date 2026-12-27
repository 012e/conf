package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// AddBackendFlag registers a persistent --backend flag scoped to a command subtree.
func AddBackendFlag(cmd *cobra.Command, target *string, domainName string) {
	cmd.PersistentFlags().StringVar(target, "backend", "", fmt.Sprintf("Force a specific %s tool for this command", domainName))
}

// AddLocalBackendFlag registers a non-persistent --backend flag for a single command.
func AddLocalBackendFlag(cmd *cobra.Command, target *string, domainName string) {
	cmd.Flags().StringVar(target, "backend", "", fmt.Sprintf("Force a specific %s tool for this command", domainName))
}
