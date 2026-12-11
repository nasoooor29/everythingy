package cmd

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nasoooor29/everythingy/internal/search"
	"github.com/spf13/cobra"
)

func newSearchCmd(path *string) *cobra.Command {
	var searchBy, sortBy, ext string
	var reverse bool
	command := &cobra.Command{Use: "search [query]", Short: "Search indexed files", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		query := ""
		if len(args) > 0 {
			query = args[0]
		}
		return runSearch(*path, query, searchBy, sortBy, ext, reverse, cmd.OutOrStdout())
	}}
	command.Flags().StringVar(&searchBy, "search-by", "name", "match name or path")
	command.Flags().StringVar(&sortBy, "sort", "path", "sort by path, name, or extension")
	command.Flags().BoolVar(&reverse, "reverse", false, "reverse result order")
	command.Flags().StringVar(&ext, "ext", "", "filter by file extension")
	return command
}

func runSearch(path, query, searchBy, sortBy, extension string, reverse bool, stdout io.Writer) error {
	c, err := loadConfig(path)
	if err != nil {
		return err
	}
	if searchBy != "name" && searchBy != "path" {
		return fmt.Errorf("invalid search field %q (use name or path)", searchBy)
	}
	if sortBy != "path" && sortBy != "name" && sortBy != "extension" {
		return fmt.Errorf("invalid sort field %q (use path, name, or extension)", sortBy)
	}
	ext := strings.ToLower(strings.TrimPrefix(extension, "."))
	results := make(map[string]search.Result)
	if err := search.SearchResults(c.Index.Database, query, searchBy == "path", func(result search.Result) error {
		if ext != "" && strings.ToLower(strings.TrimPrefix(filepath.Ext(result.Path), ".")) != ext {
			return nil
		}
		previous, found := results[result.Path]
		if !found || (previous.Offline && !result.Offline) {
			results[result.Path] = result
		}
		return nil
	}); err != nil {
		return err
	}
	ordered := make([]search.Result, 0, len(results))
	for _, result := range results {
		ordered = append(ordered, result)
	}
	key := func(path string) string {
		switch sortBy {
		case "name":
			return strings.ToLower(filepath.Base(path))
		case "extension":
			return strings.ToLower(filepath.Ext(path))
		default:
			return strings.ToLower(path)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		a, b := key(ordered[i].Path), key(ordered[j].Path)
		if a == b {
			a, b = ordered[i].Path, ordered[j].Path
		}
		if reverse {
			return a > b
		}
		return a < b
	})
	for _, result := range ordered {
		if result.Offline {
			if _, err := fmt.Fprintln(stdout, result.Path+"\t[offline]"); err != nil {
				return err
			}
		} else if _, err := fmt.Fprintln(stdout, result.Path); err != nil {
			return err
		}
	}
	return nil
}
