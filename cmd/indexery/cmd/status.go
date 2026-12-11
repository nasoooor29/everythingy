package cmd

import (
	"fmt"
	"io"

	"github.com/nasoooor29/everythingy/internal/store"
	"github.com/spf13/cobra"
)

func newStatusCmd(path *string) *cobra.Command {
	return &cobra.Command{Use: "status", Short: "Show the last committed volume status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return runStatus(*path, cmd.OutOrStdout())
	}}
}

func runStatus(path string, stdout io.Writer) error {
	c, err := loadConfig(path)
	if err != nil {
		return err
	}
	roots := make([]string, 0, len(c.Volumes))
	for _, volume := range c.Volumes {
		roots = append(roots, volume.Path)
	}
	statuses, err := store.Status(c.Index.Database, roots)
	if err != nil {
		return err
	}
	for _, root := range roots {
		s := statuses[root]
		state := "unknown"
		if s.Known {
			state = "online"
			if s.Offline {
				state = "offline"
			}
		}
		if _, err := fmt.Fprintf(stdout, "volume %s: status=%s entries=%d\n", root, state, s.Entries); err != nil {
			return err
		}
	}
	return nil
}
