package indexer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/config"
)

type traversalError struct {
	path     string
	err      error
	watching bool
}

func (e *traversalError) Error() string { return fmt.Sprintf("%s: %v", e.path, e.err) }
func (e *traversalError) Unwrap() error { return e.err }

type result struct {
	paths []string
	dirs  []string
	err   error
}

func (i *Indexer) scanTree(ctx context.Context, tx *lmdb.Txn, db lmdb.DBI, v *volume, mounts config.Mounts, root *os.Root, start string, generation [16]byte, count *int, skipped map[string]bool) error {
	jobs := make(chan string)
	results := make(chan result, max(1, v.Workers))
	var workers sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)
	for n := 0; n < max(1, v.Workers); n++ {
		workers.Go(func() {
			for dir := range jobs {
				r := i.readDir(root, dir, v, mounts)
				select {
				case results <- r:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	defer func() { cancel(); close(jobs); workers.Wait() }()
	queue := []string{start}
	active := 0
	for len(queue) > 0 || active > 0 {
		var out chan string
		var next string
		if len(queue) > 0 {
			out = jobs
			next = queue[0]
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- next:
			queue = queue[1:]
			active++
		case r := <-results:
			active--
			if r.err != nil {
				var traversal *traversalError
				if errors.As(r.err, &traversal) && !traversal.watching && errors.Is(r.err, os.ErrPermission) && traversal.path != v.Path {
					skipped[traversal.path] = true
					if i.Warning != nil {
						i.Warning(r.err)
					}
					continue
				}
				return r.err
			}
			queue = append(queue, r.dirs...)
			for _, path := range r.paths {
				if err := putPath(tx, db, v.root, generation, path); err != nil {
					return err
				}
				if count != nil {
					*count++
					if *count%10000 == 0 && i.Progress != nil {
						i.Progress(v.Path, *count, false)
					}
				}
			}
		}
	}
	return nil
}

func (i *Indexer) readDir(root *os.Root, dir string, v *volume, mounts config.Mounts) result {
	relative, err := filepath.Rel(v.Path, dir)
	if err != nil {
		return result{err: err}
	}
	file, err := root.OpenFile(relative, syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return result{err: &traversalError{path: dir, err: err}}
	}
	defer file.Close()
	if v.watch != nil {
		if err := v.watch.add(dir, file.Fd()); err != nil {
			return result{err: &traversalError{path: dir, err: fmt.Errorf("install watch: %w", err), watching: true}}
		}
	}
	entries, err := file.ReadDir(-1)
	if err != nil {
		return result{err: &traversalError{path: dir, err: err}}
	}
	r := result{paths: []string{dir}}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !i.included(path, v, mounts) {
			continue
		}
		if entry.IsDir() {
			r.dirs = append(r.dirs, path)
		} else {
			r.paths = append(r.paths, path)
		}
	}
	return r
}
