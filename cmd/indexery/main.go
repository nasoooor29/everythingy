package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/indexer"
	"github.com/nasoooor29/everythingy/internal/search"
	"github.com/nasoooor29/everythingy/internal/store"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "indexery:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("indexery", flag.ContinueOnError)
	flags.SetOutput(stderr)
	query := flags.String("search", "", "search filenames containing text")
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
	if searchRequested {
		return search.SearchResults(c.Index.Database, *query, func(result search.Result) error {
			if result.Offline {
				_, err := fmt.Fprintln(stdout, result.Path+"\t[offline]")
				return err
			}
			_, err := fmt.Fprintln(stdout, result.Path)
			return err
		})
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
