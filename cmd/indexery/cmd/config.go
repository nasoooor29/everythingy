package cmd

import (
	"fmt"

	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/spf13/cobra"
)

func newConfigCmd(path *string) *cobra.Command {
	command := &cobra.Command{Use: "config", Short: "Manage configuration"}
	command.AddCommand(newGenerateCmd(path))
	return command
}

func newGenerateCmd(path *string) *cobra.Command {
	var generatePath string
	command := &cobra.Command{Use: "generate", Short: "Create a config if it does not exist", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if generatePath != "" && *path != "" {
			return fmt.Errorf("--path and --config cannot be combined")
		}
		selected := *path
		if generatePath != "" {
			selected = generatePath
		}
		selected, err := configPath(selected)
		if err != nil {
			return err
		}
		if _, err := config.Load(selected); err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), selected)
		return err
	}}
	command.Flags().StringVar(&generatePath, "path", "", "config file path")
	return command
}
