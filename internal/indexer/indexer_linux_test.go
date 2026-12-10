package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/store"
)

func paths(t *testing.T, env *lmdb.Env) []string {
	t.Helper()
	var paths []string
	err := env.View(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err != nil {
			return err
		}
		c, err := tx.OpenCursor(db)
		if err != nil {
			return err
		}
		defer c.Close()
		_, v, err := c.Get(nil, nil, lmdb.First)
		for err == nil {
			paths = append(paths, string(v[16:]))
			_, v, err = c.Get(nil, nil, lmdb.Next)
		}
		if lmdb.IsNotFound(err) {
			return nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	return paths
}
func hasPath(p []string, s string) bool {
	for _, v := range p {
		if v == s {
			return true
		}
	}
	return false
}
func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("index did not converge")
}
func TestScanAndLiveRecovery(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	os.Mkdir(root, 0700)
	db := filepath.Join(dir, "index.db")
	old := filepath.Join(root, "old")
	os.WriteFile(old, nil, 0600)
	cfg := &config.Config{Index: config.Index{Database: db}, Volumes: []config.Volume{{Path: root, Workers: 2, Monitor: "fanotify"}}}
	env, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := New(env, cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- idx.Run(ctx) }()
	waitFor(t, func() bool { return hasPath(paths(t, env), old) })
	sub := filepath.Join(root, "sub")
	os.Mkdir(sub, 0700)
	file := filepath.Join(sub, "file")
	os.WriteFile(file, nil, 0600)
	os.Remove(old)
	waitFor(t, func() bool { p := paths(t, env); return hasPath(p, file) && !hasPath(p, old) })
	moved := filepath.Join(root, "moved")
	os.Rename(sub, moved)
	waitFor(t, func() bool { p := paths(t, env); return hasPath(p, filepath.Join(moved, "file")) && !hasPath(p, file) })
	// The same coalesced signal is used for kernel overflow and a full event queue.
	missed := filepath.Join(root, "missed")
	os.WriteFile(missed, nil, 0600)
	idx.notify()
	waitFor(t, func() bool { return hasPath(paths(t, env), missed) })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	idx.Close()
	env.Close()
	os.Remove(missed)
	offline := filepath.Join(root, "offline")
	os.WriteFile(offline, nil, 0600)
	env, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	idx, err = New(env, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := paths(t, env)
	if hasPath(p, missed) || !hasPath(p, offline) {
		t.Fatalf("restart: %v", p)
	}
}
func TestFailedScanRetainsRecords(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	os.Mkdir(root, 0700)
	file := filepath.Join(root, "file")
	os.WriteFile(file, nil, 0600)
	env, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	idx, err := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 1}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(root)
	if err = idx.Scan(context.Background()); err == nil {
		t.Fatal("expected scan failure")
	}
	if !hasPath(paths(t, env), file) {
		t.Fatal("lost prior record")
	}
}
func BenchmarkScan(b *testing.B) {
	dir := b.TempDir()
	root := filepath.Join(dir, "root")
	os.Mkdir(root, 0700)
	for d := 0; d < 100; d++ {
		sub := filepath.Join(root, fmt.Sprint(d))
		os.Mkdir(sub, 0700)
		for f := 0; f < 100; f++ {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprint(f)), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	env, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		b.Fatal(err)
	}
	defer env.Close()
	idx, _ := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 4}}}, false)
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if err := idx.Scan(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(10000, "files/op")
}
func BenchmarkWrite(b *testing.B) {
	env, err := store.Open(filepath.Join(b.TempDir(), "db"))
	if err != nil {
		b.Fatal(err)
	}
	defer env.Close()
	idx, _ := New(env, &config.Config{}, false)
	var root [32]byte
	var gen [16]byte
	p := make([]string, 1000)
	for n := range p {
		p[n] = fmt.Sprintf("/benchmark/path/%d", n)
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if err := idx.write(root, gen, p); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(1000, "paths/op")
}

func TestRemoveMultipleStaleRecords(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	os.Mkdir(root, 0700)
	for n := 0; n < 20; n++ {
		os.WriteFile(filepath.Join(root, fmt.Sprint(n)), nil, 0600)
	}
	env, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	idx, _ := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 2}}}, false)
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		os.Remove(filepath.Join(root, entry.Name()))
	}
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := paths(t, env); len(got) != 1 || got[0] != root {
		t.Fatalf("stale records: %v", got)
	}
}

func BenchmarkTraversal(b *testing.B) {
	dir := b.TempDir()
	for d := 0; d < 100; d++ {
		sub := filepath.Join(dir, fmt.Sprint(d))
		os.Mkdir(sub, 0700)
		for f := 0; f < 100; f++ {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprint(f)), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	idx := &Indexer{fd: -1, config: &config.Config{}}
	v := config.Volume{Path: dir}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		queue := []string{dir}
		for len(queue) > 0 {
			r := idx.readDir(queue[0], v, nil)
			if r.err != nil {
				b.Fatal(r.err)
			}
			queue = append(queue[1:], r.dirs...)
		}
	}
	b.ReportMetric(10000, "files/op")
}

func TestSearchSnapshotFilesExcluded(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "index.db")
	for _, path := range []string{db, db + "-lock", db + "-search", db + "-search-tmp-test", filepath.Join(dir, "visible")} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	idx := &Indexer{fd: -1, config: &config.Config{Index: config.Index{Database: db}}}
	result := idx.readDir(dir, config.Volume{Path: dir}, nil)
	if result.err != nil {
		t.Fatal(result.err)
	}
	if len(result.paths) != 2 || !hasPath(result.paths, filepath.Join(dir, "visible")) {
		t.Fatalf("unexpected paths: %v", result.paths)
	}
}
