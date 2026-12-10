package indexer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/config"
)

const batchSize = 1024

type Indexer struct {
	env    *lmdb.Env
	config *config.Config
	fd     int
	events chan struct{}
}

// New creates a bounded notification queue. Watches are installed before each directory is read.
func New(env *lmdb.Env, c *config.Config, watch bool) (*Indexer, error) {
	i := &Indexer{env: env, config: c, fd: -1, events: make(chan struct{}, 1)}
	if watch {
		for _, v := range c.Volumes {
			if v.Monitor == "fanotify" {
				fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
				if err != nil {
					return nil, err
				}
				i.fd = fd
				break
			}
		}
	}
	return i, nil
}

func (i *Indexer) Close() error {
	if i.fd >= 0 {
		return syscall.Close(i.fd)
	}
	return nil
}

func (i *Indexer) notify() {
	select {
	case i.events <- struct{}{}:
	default:
	}
}

func (i *Indexer) readEvents(ctx context.Context) error {
	if i.fd < 0 {
		<-ctx.Done()
		return nil
	}
	buf := make([]byte, 64*1024)
	for {
		n, err := syscall.Read(i.fd, buf)
		if n > 0 {
			i.notify()
		}
		if err != nil && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("read filesystem events: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Run reconciles at startup and after any event, including kernel queue overflow.
func (i *Indexer) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 1)
	go func() { errs <- i.readEvents(ctx) }()
	var interval time.Duration
	for _, v := range i.config.Volumes {
		if v.Monitor == "scheduled" && (interval == 0 || v.Interval < interval) {
			interval = v.Interval
		}
	}
	var ticks <-chan time.Time
	if interval > 0 {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		if err := i.Scan(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if os.IsNotExist(err) {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(100 * time.Millisecond):
					continue
				}
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-errs:
			return err
		case <-i.events:
		case <-ticks:
		}
	}
}

func inside(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, string(os.PathSeparator))+string(os.PathSeparator))
}

// Scan reconciles each configured root independently, retaining records for unavailable roots.
func (i *Indexer) Scan(ctx context.Context) error {
	mounts, err := config.MountPaths()
	if err != nil {
		return err
	}
	for _, v := range i.config.Volumes {
		if v.Scanner == "mft" {
			return fmt.Errorf("%s: mft scanner is not implemented", v.Path)
		}
		if v.SkipIfUnmounted && !mounts[v.Path] {
			continue
		}
		if err := i.scanVolume(ctx, v, mounts); err != nil {
			return fmt.Errorf("scan %s: %w", v.Path, err)
		}
	}
	return nil
}

type result struct {
	paths []string
	dirs  []string
	err   error
}

func (i *Indexer) scanVolume(ctx context.Context, v config.Volume, mounts map[string]bool) error {
	var generation [16]byte
	if _, err := rand.Read(generation[:]); err != nil {
		return err
	}
	rootHash := sha256.Sum256([]byte(v.Path))
	jobs := make(chan string)
	results := make(chan result, v.Workers)
	var workers sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for n := 0; n < v.Workers; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for dir := range jobs {
				r := i.readDir(dir, v, mounts)
				select {
				case results <- r:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	defer func() { cancel(); close(jobs); workers.Wait() }()
	queue := []string{v.Path}
	active := 0
	pending := make([]string, 0, batchSize)
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		err := i.write(rootHash, generation, pending)
		pending = pending[:0]
		return err
	}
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
				return r.err
			}
			queue = append(queue, r.dirs...)
			for _, p := range r.paths {
				pending = append(pending, p)
				if len(pending) == batchSize {
					if err := flush(); err != nil {
						return err
					}
				}
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return i.removeStale(rootHash, generation)
}

func (i *Indexer) readDir(dir string, v config.Volume, mounts map[string]bool) result {
	if i.fd >= 0 && v.Monitor == "fanotify" {
		_, err := syscall.InotifyAddWatch(i.fd, dir, syscall.IN_CREATE|syscall.IN_DELETE|syscall.IN_MOVED_FROM|syscall.IN_MOVED_TO|syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF|syscall.IN_ATTRIB|syscall.IN_ONLYDIR)
		if err != nil {
			return result{err: fmt.Errorf("watch %s: %w", dir, err)}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return result{err: err}
	}
	r := result{paths: []string{dir}}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path == i.config.Index.Database || path == i.config.Index.Database+"-lock" || path == i.config.Index.Database+"-search" || strings.HasPrefix(path, i.config.Index.Database+"-search-tmp-") {
			continue
		}
		excluded := false
		for _, e := range v.Exclude {
			if inside(path, e) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		if entry.IsDir() {
			if !v.CrossMounts && mounts[path] {
				continue
			}
			r.dirs = append(r.dirs, path)
		} else {
			r.paths = append(r.paths, path)
		}
	}
	return r
}

func (i *Indexer) update(fn func(*lmdb.Txn) error) error {
	for {
		err := i.env.Update(fn)
		if !lmdb.IsMapFull(err) {
			return err
		}
		info, e := i.env.Info()
		if e != nil {
			return e
		}
		if e = i.env.SetMapSize(info.MapSize * 2); e != nil {
			return e
		}
	}
}

// Keys are hashes so long filesystem paths are not limited by LMDB's key size.
func (i *Indexer) write(root [32]byte, generation [16]byte, paths []string) error {
	return i.update(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err != nil {
			return err
		}
		for _, p := range paths {
			hash := sha256.Sum256([]byte(p))
			key := append(root[:], hash[:]...)
			value := append(generation[:], []byte(p)...)
			if err = tx.Put(db, key, value, 0); err != nil {
				return err
			}
		}
		return nil
	})
}
func (i *Indexer) removeStale(root [32]byte, generation [16]byte) error {
	return i.update(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err != nil {
			return err
		}
		c, err := tx.OpenCursor(db)
		if err != nil {
			return err
		}
		defer c.Close()
		k, v, err := c.Get(root[:], nil, lmdb.SetRange)
		for err == nil && bytes.HasPrefix(k, root[:]) {
			if len(v) < 16 || !bytes.Equal(v[:16], generation[:]) {
				if err = c.Del(0); err != nil {
					return err
				}
			}
			k, v, err = c.Get(nil, nil, lmdb.Next)
		}
		if lmdb.IsNotFound(err) {
			return nil
		}
		return err
	})
}
