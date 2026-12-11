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
		k, v, err := c.Get(nil, nil, lmdb.First)
		for err == nil {
			if len(k) == 64 {
				paths = append(paths, string(v[16:]))
			}
			k, v, err = c.Get(nil, nil, lmdb.Next)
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
	idx := New(env, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- idx.Run(ctx, nil, nil) }()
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
	sibling := filepath.Join(root, "moved-sibling")
	os.WriteFile(sibling, nil, 0600)
	os.RemoveAll(moved)
	waitFor(t, func() bool {
		p := paths(t, env)
		return hasPath(p, sibling) && !hasPath(p, moved) && !hasPath(p, filepath.Join(moved, "file"))
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	env.Close()
	os.Remove(sibling)
	offline := filepath.Join(root, "offline")
	os.WriteFile(offline, nil, 0600)
	env, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	idx = New(env, cfg)
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := paths(t, env)
	if hasPath(p, sibling) || !hasPath(p, offline) {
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
	idx := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 1}}})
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
	idx := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 4}}})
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
	idx := New(env, &config.Config{})
	var root [32]byte
	var gen [16]byte
	p := make([]string, 1000)
	for n := range p {
		p[n] = fmt.Sprintf("/benchmark/path/%d", n)
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if err := idx.update(func(tx *lmdb.Txn, db lmdb.DBI) error {
			for _, path := range p {
				if err := putPath(tx, db, root, gen, path); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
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
	idx := New(env, &config.Config{Volumes: []config.Volume{{Path: root, Workers: 2}}})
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
	idx := New(nil, &config.Config{})
	v := &volume{Volume: config.Volume{Path: dir}}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		queue := []string{dir}
		for len(queue) > 0 {
			r := idx.readDir(root, queue[0], v, nil)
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
	idx := New(nil, &config.Config{Index: config.Index{Database: db}})
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result := idx.readDir(root, dir, &volume{Volume: config.Volume{Path: dir}}, nil)
	if result.err != nil {
		t.Fatal(result.err)
	}
	if len(result.paths) != 2 || !hasPath(result.paths, filepath.Join(dir, "visible")) {
		t.Fatalf("unexpected paths: %v", result.paths)
	}
}

func TestScanSkipsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read protected directories")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	protected := filepath.Join(root, "protected")
	if err := os.MkdirAll(protected, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(protected, "old")
	if err := os.WriteFile(old, nil, 0600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "index.db")
	env, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	idx := New(env, &config.Config{Index: config.Index{Database: db}, Volumes: []config.Volume{{Path: root}}})
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(protected, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(protected, 0700)
	fresh := filepath.Join(root, "fresh")
	if err := os.WriteFile(fresh, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var warnings []error
	idx.Warning = func(err error) { warnings = append(warnings, err) }
	if err := idx.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := paths(t, env)
	if !hasPath(got, old) || !hasPath(got, fresh) || len(warnings) != 1 {
		t.Fatalf("paths %v, warnings %v", got, warnings)
	}
}
