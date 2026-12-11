package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/indexer"
	"github.com/nasoooor29/everythingy/internal/store"
	"github.com/spf13/cobra"
)

// Execute runs the CLI with the supplied arguments and output streams.
func Execute(args []string, stdout, stderr io.Writer) error {
	var path string
	root := &cobra.Command{Use: "indexery", Short: "Index and search files", SilenceUsage: true, SilenceErrors: true, Args: cobra.NoArgs}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	root.PersistentFlags().StringVar(&path, "config", "", "YAML config path")
	root.RunE = func(cmd *cobra.Command, args []string) error { return runIndexer(path, false, stdout, stderr) }
	root.AddCommand(&cobra.Command{Use: "daemon", Short: "Index and monitor configured volumes", Args: cobra.NoArgs, RunE: root.RunE})
	root.AddCommand(newIndexCmd(&path), newSearchCmd(&path), newStatusCmd(&path), newConfigCmd(&path))
	return root.Execute()
}

func configPath(path string) (string, error) {
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(dir, "indexery", "config.yaml")
	}
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
		return filepath.Abs(path)
	}
	return path, nil
}

func loadConfig(path string) (*config.Config, error) {
	path, err := configPath(path)
	if err != nil {
		return nil, err
	}
	return config.Load(path)
}

func runIndexer(path string, once bool, stdout, stderr io.Writer) error {
	path, err := configPath(path)
	if err != nil {
		return err
	}
	c, err := config.Load(path)
	if err != nil {
		return err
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
	if once {
		err = index.Scan(ctx)
	} else {
		err = index.Run(ctx, func() (*config.Config, error) { return config.Reload(path) },
			func(err error) { fmt.Fprintln(stderr, "indexery:", err) })
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "indexing stopped")
	return nil
}
