package indexer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/store"
)

const (
	eventInterval = 50 * time.Millisecond
	checkInterval = 250 * time.Millisecond
)

type Indexer struct {
	env      *lmdb.Env
	config   *config.Config
	volumes  []*volume
	Progress func(path string, count int, done bool)
	Warning  func(error)
}

type volume struct {
	config.Volume
	root      [32]byte
	state     byte
	identity  os.FileInfo
	mountID   string
	dbAlias   string
	watch     *watcher
	nextScan  time.Time
	lastError string
}

func New(env *lmdb.Env, c *config.Config) *Indexer {
	return &Indexer{env: env, config: c}
}

func (i *Indexer) configure(c *config.Config) error {
	previous := make(map[string]*volume, len(i.volumes))
	for _, v := range i.volumes {
		previous[v.Path] = v
	}
	roots := make(map[[32]byte]bool, len(c.Volumes))
	volumes := make([]*volume, 0, len(c.Volumes))
	for _, settings := range c.Volumes {
		v := previous[settings.Path]
		if v == nil || !reflect.DeepEqual(v.Volume, settings) {
			v = &volume{Volume: settings, root: sha256.Sum256([]byte(settings.Path))}
		} else {
			delete(previous, v.Path)
		}
		roots[v.root] = true
		volumes = append(volumes, v)
	}
	if err := i.pruneRoots(roots); err != nil {
		return err
	}
	if err := i.env.View(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err != nil {
			return err
		}
		for _, v := range volumes {
			v.state, err = store.VolumeState(tx, db, v.root[:])
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, v := range previous {
		v.closeWatch()
	}
	i.config, i.volumes = c, volumes
	return nil
}

func (v *volume) closeWatch() {
	if v.watch != nil {
		v.watch.close()
		v.watch = nil
	}
}

// Scan reconciles all roots once and reports failures after visiting every root.
func (i *Indexer) Scan(ctx context.Context) error {
	if err := i.configure(i.config); err != nil {
		return err
	}
	mounts, err := config.MountPaths()
	if err != nil {
		return err
	}
	var failures []error
	for _, v := range i.volumes {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := i.checkVolume(ctx, v, mounts, false)
		if err != nil && !(v.SkipIfUnmounted && mounts.At(v.Path) == "" && errors.Is(err, os.ErrNotExist)) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Run applies live events and checks configuration, volume availability, and scan deadlines.
func (i *Indexer) Run(ctx context.Context, reload func() (*config.Config, error), report func(error)) error {
	if err := i.configure(i.config); err != nil {
		return err
	}
	defer func() {
		for _, v := range i.volumes {
			v.closeWatch()
		}
	}()
	var mounts config.Mounts
	var lastReloadError string
	refresh := func() error {
		if reload != nil {
			c, err := reload()
			if err == nil && c.Index.Database != i.config.Index.Database {
				err = fmt.Errorf("changing index.database requires a restart")
			}
			if err == nil && !reflect.DeepEqual(i.config, c) {
				if err := i.configure(c); err != nil {
					return err
				}
			}
			if err != nil {
				err = fmt.Errorf("reload config: %w", err)
			}
			reportError(report, &lastReloadError, err)
		}
		var err error
		mounts, err = config.MountPaths()
		if err != nil {
			return err
		}
		for _, v := range i.volumes {
			if ctx.Err() != nil {
				break
			}
			err := i.checkVolume(ctx, v, mounts, true)
			var traversal *traversalError
			if err != nil && !errors.As(err, &traversal) {
				return err
			}
			reportError(report, &v.lastError, err)
		}
		return nil
	}
	if err := refresh(); err != nil && ctx.Err() == nil {
		return err
	}
	checks := time.NewTicker(checkInterval)
	defer checks.Stop()
	events := time.NewTicker(eventInterval)
	defer events.Stop()
	scans := time.NewTimer(time.Hour)
	scans.Stop()
	defer scans.Stop()
	for {
		var deadline time.Time
		for _, v := range i.volumes {
			if v.identity != nil && !v.nextScan.IsZero() && (deadline.IsZero() || v.nextScan.Before(deadline)) {
				deadline = v.nextScan
			}
		}
		var due <-chan time.Time
		if !deadline.IsZero() {
			scans.Reset(time.Until(deadline))
			due = scans.C
		}
		var err error
		select {
		case <-ctx.Done():
			return nil
		case <-checks.C:
			err = refresh()
		case <-due:
			err = refresh()
		case <-events.C:
			for _, v := range i.volumes {
				if v.watch == nil || v.nextScan.IsZero() || ctx.Err() != nil {
					continue
				}
				err = i.applyEvents(ctx, v, mounts)
				if err != nil {
					break
				}
			}
		}
		scans.Stop()
		if err != nil && ctx.Err() == nil {
			return err
		}
	}
}

func reportError(report func(error), previous *string, err error) {
	if err == nil {
		*previous = ""
	} else if *previous != err.Error() {
		*previous = err.Error()
		if report != nil {
			report(err)
		}
	}
}

func (v *volume) available(mountID string) (os.FileInfo, error) {
	if (v.SkipIfUnmounted || v.state&store.MountPoint != 0) && mountID == "" {
		return nil, fmt.Errorf("mount unavailable: %w", os.ErrNotExist)
	}
	info, err := os.Stat(v.Path)
	if err == nil && !info.IsDir() {
		return nil, fmt.Errorf("root is not a directory")
	}
	return info, err
}

func (i *Indexer) checkVolume(ctx context.Context, v *volume, mounts config.Mounts, live bool) error {
	mountID := mounts.At(v.Path)
	info, err := v.available(mountID)
	if err != nil {
		v.closeWatch()
		v.identity = nil
		v.nextScan = time.Time{}
		if saveErr := i.setState(v, v.state|store.Offline); saveErr != nil {
			return saveErr
		}
		return &traversalError{path: v.Path, err: err}
	}
	if live && v.identity != nil && mountID == v.mountID && os.SameFile(info, v.identity) && time.Now().Before(v.nextScan) {
		return nil
	}
	if v.Scanner == "mft" {
		return &traversalError{path: v.Path, err: errors.New("mft scanner is not implemented")}
	}
	v.dbAlias = databaseAlias(i.config.Index.Database, v.Path)
	v.closeWatch()
	if live && v.Monitor == "fanotify" {
		v.watch, err = newWatcher()
		if err != nil {
			v.identity = nil
			return &traversalError{path: v.Path, err: fmt.Errorf("open watcher: %w", err), watching: true}
		}
	}
	state := v.state &^ store.Offline
	if mountID != "" {
		state |= store.MountPoint
	}
	err = i.reconcile(ctx, v, mounts, info, state, mountID)
	if err != nil {
		v.closeWatch()
		v.identity = nil
		var traversal *traversalError
		if errors.As(err, &traversal) && traversal.path == v.Path && !traversal.watching {
			if saveErr := i.setState(v, state|store.Offline); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	v.identity, v.state, v.mountID = info, state, mountID
	interval := v.Interval
	if interval <= 0 {
		interval = config.DefaultInterval
	}
	v.nextScan = time.Now().Add(interval)
	return nil
}

func inside(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

func databaseAlias(database, root string) string {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(database))
	if err != nil || !inside(dir, realRoot) {
		return ""
	}
	relative, err := filepath.Rel(realRoot, dir)
	if err != nil {
		return ""
	}
	return filepath.Join(root, relative, filepath.Base(database))
}

func indexFile(path, db string) bool {
	return db != "" && (path == db || path == db+"-lock" || path == db+"-search" || strings.HasPrefix(path, db+"-search-tmp-"))
}

func (i *Indexer) included(path string, v *volume, mounts config.Mounts) bool {
	if indexFile(path, i.config.Index.Database) || indexFile(path, v.dbAlias) {
		return false
	}
	for _, excluded := range v.Exclude {
		if inside(path, excluded) {
			return false
		}
	}
	return v.CrossMounts || mounts[path] == ""
}

func (i *Indexer) applyEvents(ctx context.Context, v *volume, mounts config.Mounts) error {
	changes, reconcile, err := v.watch.read(v.Path)
	if reconcile || err != nil {
		v.nextScan = time.Time{}
		return nil
	}
	if len(changes) == 0 {
		return nil
	}
	mountID := mounts.At(v.Path)
	info, err := v.available(mountID)
	if err != nil || mountID != v.mountID || !os.SameFile(info, v.identity) {
		v.nextScan = time.Time{}
		return nil
	}
	paths := make([]string, 0, len(changes))
	for path := range changes {
		if i.included(path, v, mounts) {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	root, err := os.OpenRoot(v.Path)
	if err != nil {
		v.nextScan = time.Time{}
		return nil
	}
	defer root.Close()
	// Handle a changed directory before events queued by its previous contents.
	sort.Strings(paths)
	err = i.update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		var generation [16]byte
		if _, err := rand.Read(generation[:]); err != nil {
			return err
		}
		reconciled := make(map[string]bool)
		staleTrees := make(map[string]bool)
		skipped := make(map[string]bool)
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return err
			}
			covered := false
			for parent := filepath.Dir(path); parent != v.Path && inside(parent, v.Path); parent = filepath.Dir(parent) {
				if reconciled[parent] || (!v.CrossMounts && mounts[parent] != "") {
					covered = true
					break
				}
			}
			if covered {
				continue
			}
			relative, err := filepath.Rel(v.Path, path)
			if err != nil {
				return err
			}
			info, err := root.Lstat(relative)
			missing := os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)
			if err != nil && !missing {
				return &traversalError{path: path, err: err}
			}
			directory := !missing && info.IsDir()
			if changes[path] {
				v.watch.removeTree(path)
			}
			key := pathKey(v.root, path)
			if directory || changes[path] {
				if _, err := tx.Get(db, key[:]); err == nil {
					staleTrees[path] = true
				} else if !lmdb.IsNotFound(err) {
					return err
				}
				reconciled[path] = true
			}
			if directory {
				if err := i.scanTree(ctx, tx, db, v, mounts, root, path, generation, nil, skipped); err != nil {
					return err
				}
				continue
			}
			if missing {
				if err := tx.Del(db, key[:], nil); err != nil && !lmdb.IsNotFound(err) {
					return err
				}
				continue
			}
			if err := putPath(tx, db, v.root, generation, path); err != nil {
				return err
			}
		}
		if len(staleTrees) != 0 {
			affected := func(path string) bool {
				for path != v.Path && inside(path, v.Path) {
					if skipped[path] {
						return false
					}
					if staleTrees[path] {
						return true
					}
					path = filepath.Dir(path)
				}
				return false
			}
			if err := removeStale(tx, db, v.root, generation, affected); err != nil {
				return err
			}
		}
		return v.checkIdentity(v.identity, mountID)
	})
	var traversal *traversalError
	if errors.As(err, &traversal) {
		v.nextScan = time.Time{}
		return nil
	}
	return err
}

func (v *volume) checkIdentity(expected os.FileInfo, mountID string) error {
	info, err := v.available(mountID)
	if err == nil && !os.SameFile(expected, info) {
		err = fmt.Errorf("root changed during indexing")
	}
	if err != nil {
		return &traversalError{path: v.Path, err: err}
	}
	return nil
}

func (i *Indexer) reconcile(ctx context.Context, v *volume, mounts config.Mounts, info os.FileInfo, state byte, mountID string) error {
	root, err := os.OpenRoot(v.Path)
	if err != nil {
		return &traversalError{path: v.Path, err: err}
	}
	defer root.Close()
	if i.Progress != nil {
		i.Progress(v.Path, 0, false)
	}
	var count int
	// Publish the scan and the deletion of old paths together.
	err = i.update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		count = 0
		skipped := make(map[string]bool)
		var generation [16]byte
		if _, err := rand.Read(generation[:]); err != nil {
			return err
		}
		if err := i.scanTree(ctx, tx, db, v, mounts, root, v.Path, generation, &count, skipped); err != nil {
			return err
		}
		if err := removeStale(tx, db, v.root, generation, func(path string) bool {
			for current := path; inside(current, v.Path); current = filepath.Dir(current) {
				if skipped[current] {
					return false
				}
				if current == v.Path {
					break
				}
			}
			return true
		}); err != nil {
			return err
		}
		if mountID != "" {
			current, err := config.MountPaths()
			if err != nil {
				return err
			}
			if current.At(v.Path) != mountID {
				return &traversalError{path: v.Path, err: fmt.Errorf("mount changed during indexing")}
			}
		}
		if err := v.checkIdentity(info, mountID); err != nil {
			return err
		}
		return tx.Put(db, v.root[:], []byte{state}, 0)
	})
	if err == nil && i.Progress != nil {
		i.Progress(v.Path, count, true)
	}
	return err
}
