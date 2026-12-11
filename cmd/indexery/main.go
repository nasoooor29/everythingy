package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/indexer"
	"github.com/nasoooor29/everythingy/internal/search"
	"github.com/nasoooor29/everythingy/internal/store"
	"github.com/spf13/cobra"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "indexery:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	// Preserve the original single-dash interface for existing scripts.
	if len(args) > 0 && strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[0], "--") && args[0] != "-h" {
		return runLegacy(args, stdout, stderr)
	}
	var path string
	root := &cobra.Command{Use: "indexery", Short: "Index and search files", SilenceUsage: true, SilenceErrors: true, Args: cobra.NoArgs}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	root.PersistentFlags().StringVar(&path, "config", "", "YAML config path")
	legacyArgs := func() []string {
		if path != "" {
			return []string{"-config", path}
		}
		return nil
	}
	root.RunE = func(cmd *cobra.Command, args []string) error { return runLegacy(legacyArgs(), stdout, stderr) }
	root.AddCommand(&cobra.Command{Use: "daemon", Short: "Index and monitor configured volumes", Args: cobra.NoArgs, RunE: root.RunE})
	root.AddCommand(&cobra.Command{Use: "index", Short: "Scan configured volumes once", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return runLegacy(append(legacyArgs(), "-once"), stdout, stderr)
	}})
	root.AddCommand(&cobra.Command{Use: "status", Short: "Show the last committed volume status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return runLegacy(append(legacyArgs(), "-status"), stdout, stderr)
	}})
	var searchBy, sortBy, ext string
	var reverse bool
	searchCmd := &cobra.Command{Use: "search [query]", Short: "Search indexed files", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		query := ""
		if len(args) != 0 {
			query = args[0]
		}
		legacy := append(legacyArgs(), "-search", query, "-search-by", searchBy, "-sort", sortBy, "-ext", ext)
		if reverse {
			legacy = append(legacy, "-reverse")
		}
		return runLegacy(legacy, stdout, stderr)
	}}
	searchCmd.Flags().StringVar(&searchBy, "search-by", "name", "match name or path")
	searchCmd.Flags().StringVar(&sortBy, "sort", "path", "sort by path, name, or extension")
	searchCmd.Flags().BoolVar(&reverse, "reverse", false, "reverse result order")
	searchCmd.Flags().StringVar(&ext, "ext", "", "filter by file extension")
	root.AddCommand(searchCmd)
	configCmd := &cobra.Command{Use: "config", Short: "Manage configuration"}
	var generatePath string
	generate := &cobra.Command{Use: "generate", Short: "Create a config if it does not exist", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if generatePath != "" && path != "" {
			return fmt.Errorf("--path and --config cannot be combined")
		}
		if generatePath != "" {
			path = generatePath
		}
		if path == "" {
			dir, err := os.UserConfigDir()
			if err != nil {
				return err
			}
			path = filepath.Join(dir, "indexery", "config.yaml")
		}
		if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
			var err error
			path, err = filepath.Abs(path)
			if err != nil {
				return err
			}
		}
		if _, err := config.Load(path); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, path)
		return err
	}}
	generate.Flags().StringVar(&generatePath, "path", "", "config file path")
	configCmd.AddCommand(generate)
	root.AddCommand(configCmd)
	return root.Execute()
}

func runLegacy(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("indexery", flag.ContinueOnError)
	flags.SetOutput(stderr)
	query := flags.String("search", "", "search for text (case-insensitive)")
	searchBy := flags.String("search-by", "name", "match search text against name or path")
	sortBy := flags.String("sort", "path", "sort search results by path, name, or extension")
	reverse := flags.Bool("reverse", false, "reverse search result order")
	extension := flags.String("ext", "", "filter by file extension (for example .txt)")
	status := flags.Bool("status", false, "show the last committed status of configured volumes")
	once := flags.Bool("once", false, "scan once and exit")
	path := flags.String("config", "", "YAML config path (default: user config directory/indexery/config.yaml)")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*path = filepath.Join(dir, "indexery", "config.yaml")
	}
	// CLI config paths may be relative; paths inside the config must be absolute.
	if !filepath.IsAbs(*path) && (*path)[0] != '~' {
		absolute, err := filepath.Abs(*path)
		if err != nil {
			return err
		}
		*path = absolute
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	searchRequested := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "search" {
			searchRequested = true
		}
	})
	if *status {
		if searchRequested || *once {
			return fmt.Errorf("-status cannot be combined with -search or -once")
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
	if searchRequested {
		if *searchBy != "name" && *searchBy != "path" {
			return fmt.Errorf("invalid search field %q (use name or path)", *searchBy)
		}
		if *sortBy != "path" && *sortBy != "name" && *sortBy != "extension" {
			return fmt.Errorf("invalid sort field %q (use path, name, or extension)", *sortBy)
		}
		ext := strings.ToLower(strings.TrimPrefix(*extension, "."))
		results := make(map[string]search.Result)
		if err := search.SearchResults(c.Index.Database, *query, *searchBy == "path", func(result search.Result) error {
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
			switch *sortBy {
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
			if *reverse {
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
	if c.Index.CacheMB > 0 {
		fmt.Fprintln(stderr, "warning: cache_mb is reserved; LMDB caching is currently managed by the OS")
	}
	for _, v := range c.Volumes {
		filesystem := v.Filesystem
		if filesystem == "" {
			filesystem, err = config.DetectFilesystem(v.Path)
			if err != nil {
				// Missing drives are valid configuration; mounting and skipping belong to the scanner.
				fmt.Fprintf(stderr, "filesystem detection unavailable for %s: %v\n", v.Path, err)
				filesystem = "unknown"
			}
		}
		fmt.Fprintf(stdout, "volume %s: filesystem=%s scanner=%s monitor=%s\n", v.Path, filesystem, v.Scanner, v.Monitor)
	}
	env, err := store.Open(c.Index.Database)
	if err != nil {
		return err
	}
	defer env.Close()
	index := indexer.New(env, c)
	index.Warning = func(err error) { fmt.Fprintf(stderr, "indexery: skipping directory: %v\n", err) }
	index.Progress = func(path string, count int, done bool) {
		if done {
			fmt.Fprintf(stdout, "scan complete %s: %d entries\n", path, count)
		} else if count == 0 {
			fmt.Fprintf(stdout, "scanning %s\n", path)
		} else {
			fmt.Fprintf(stdout, "scanning %s: %d entries\n", path, count)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		err = index.Scan(ctx)
	} else {
		err = index.Run(ctx, func() (*config.Config, error) { return config.Reload(*path) },
			func(err error) { fmt.Fprintln(stderr, "indexery:", err) })
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "indexing stopped")
	return nil
}
