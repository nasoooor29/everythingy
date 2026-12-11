package cmd

import "github.com/spf13/cobra"

func newIndexCmd(path *string) *cobra.Command {
	return &cobra.Command{Use: "index", Short: "Scan configured volumes once", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return runIndexer(*path, true, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}}
}
