package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/store"
)

func createDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func createFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func rootState(t *testing.T, env *lmdb.Env, path string) byte {
	t.Helper()
	hash := sha256.Sum256([]byte(path))
	var state byte
	if err := env.View(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err == nil {
			state, err = store.VolumeState(tx, db, hash[:])
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

func openIndex(t *testing.T, database string) *lmdb.Env {
	t.Helper()
	env, err := store.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { env.Close() })
	return env
}

func TestRunReconnectAndReload(t *testing.T) {
	dir := t.TempDir()
	first := createDir(t, filepath.Join(dir, "first"))
	second := createDir(t, filepath.Join(dir, "second"))
	tree := createDir(t, filepath.Join(first, "tree"))
	old := createFile(t, filepath.Join(second, "old"))
	beforeMove := createFile(t, filepath.Join(tree, "leaf"))
	db := filepath.Join(dir, "index.db")
	cfg := filepath.Join(dir, "config.yaml")
	writeConfig := func(volumes string) {
		t.Helper()
		tmp := filepath.Join(dir, "config.tmp")
		if err := os.WriteFile(tmp, []byte(fmt.Sprintf("index: {database: %q}\nvolumes: %s\n", db, volumes)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, cfg); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(fmt.Sprintf("[{path: %q}, {path: %q}]", first, second))
	settings, err := config.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	env := openIndex(t, db)
	idx := New(env, settings)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- idx.Run(ctx, func() (*config.Config, error) { return config.Reload(cfg) }, nil) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	waitFor(t, func() bool {
		p := paths(t, env)
		return hasPath(p, old) && hasPath(p, beforeMove)
	})

	moved := filepath.Join(second, "tree")
	if err := os.Rename(tree, moved); err != nil {
		t.Fatal(err)
	}
	afterMove := filepath.Join(moved, "leaf")
	waitFor(t, func() bool {
		p := paths(t, env)
		return hasPath(p, afterMove) && !hasPath(p, beforeMove)
	})
	disconnected := filepath.Join(dir, "disconnected")
	if err := os.Rename(second, disconnected); err != nil {
		t.Fatal(err)
	}
	live := createFile(t, filepath.Join(first, "live"))
	waitFor(t, func() bool {
		p := paths(t, env)
		return rootState(t, env, second)&store.Offline != 0 && hasPath(p, old) && hasPath(p, live)
	})
	if err := os.Remove(filepath.Join(disconnected, "old")); err != nil {
		t.Fatal(err)
	}
	createFile(t, filepath.Join(disconnected, "reconnected"))
	if err := os.Rename(disconnected, second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		p := paths(t, env)
		return rootState(t, env, second)&store.Offline == 0 &&
			hasPath(p, filepath.Join(second, "reconnected")) && !hasPath(p, old)
	})
	watchedAgain := createFile(t, filepath.Join(second, "watched-again"))
	waitFor(t, func() bool { return hasPath(paths(t, env), watchedAgain) })

	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	duringEdit := createFile(t, filepath.Join(first, "during-edit"))
	waitFor(t, func() bool {
		p := paths(t, env)
		return hasPath(p, duringEdit) && hasPath(p, watchedAgain)
	})

	// Removing a configured root also purges its records if it is currently offline.
	if err := os.Rename(second, disconnected); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return rootState(t, env, second)&store.Offline != 0 })
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("daemon recreated config during edit: %v", err)
	}
	writeConfig(fmt.Sprintf("[{path: %q}]", first))
	waitFor(t, func() bool {
		p := paths(t, env)
		return hasPath(p, live) && !hasPath(p, watchedAgain) && !hasPath(p, afterMove) && rootState(t, env, second) == 0
	})
	writeConfig("[]")
	waitFor(t, func() bool { return len(paths(t, env)) == 0 })
}

func TestIndependentScanDeadlines(t *testing.T) {
	dir := t.TempDir()
	live := createDir(t, filepath.Join(dir, "live"))
	fast := createDir(t, filepath.Join(dir, "fast"))
	slow := createDir(t, filepath.Join(dir, "slow"))
	cfg := &config.Config{Volumes: []config.Volume{
		{Path: live, Monitor: "fanotify"},
		{Path: fast, Monitor: "scheduled", Interval: time.Minute},
		{Path: slow, Monitor: "scheduled", Interval: 2 * time.Hour},
	}}
	env := openIndex(t, filepath.Join(dir, "index.db"))
	idx := New(env, cfg)
	if err := idx.configure(cfg); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	check := func() {
		t.Helper()
		for _, v := range idx.volumes {
			if err := idx.checkVolume(ctx, v, nil, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer idx.volumes[0].closeWatch()
	check()
	for _, root := range []string{live, fast, slow} {
		if !hasPath(paths(t, env), root) {
			t.Fatalf("root %s missing after startup", root)
		}
	}
	if !idx.volumes[1].nextScan.Before(idx.volumes[2].nextScan) {
		t.Fatal("scheduled roots did not receive distinct deadlines")
	}

	fastFile := createFile(t, filepath.Join(fast, "new"))
	slowFile := createFile(t, filepath.Join(slow, "new"))
	liveFile := createFile(t, filepath.Join(live, "new"))
	if err := idx.applyEvents(ctx, idx.volumes[0], nil); err != nil {
		t.Fatal(err)
	}
	check()
	if p := paths(t, env); !hasPath(p, liveFile) || hasPath(p, fastFile) || hasPath(p, slowFile) {
		t.Fatalf("unrelated volume was scanned: %v", p)
	}

	idx.volumes[1].nextScan = time.Now()
	check()
	if p := paths(t, env); !hasPath(p, fastFile) || hasPath(p, slowFile) {
		t.Fatalf("fast volume deadline: %v", p)
	}
	idx.volumes[2].nextScan = time.Now()
	check()
	if !hasPath(paths(t, env), slowFile) {
		t.Fatal("slow volume did not scan at its deadline")
	}
}

func TestMissedEventRecovery(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(fmt.Sprintf("overflow=%t", overflow), func(t *testing.T) {
			dir := t.TempDir()
			db := filepath.Join(dir, "index.db")
			env := openIndex(t, db)
			cfg := &config.Config{Index: config.Index{Database: db}, Volumes: []config.Volume{{Path: dir, Monitor: "fanotify"}}}
			idx := New(env, cfg)
			if err := idx.configure(cfg); err != nil {
				t.Fatal(err)
			}
			v := idx.volumes[0]
			defer v.closeWatch()
			ctx := context.Background()
			if err := idx.checkVolume(ctx, v, nil, true); err != nil {
				t.Fatal(err)
			}
			v.closeWatch()
			missed := createFile(t, filepath.Join(dir, "missed"))
			if overflow {
				// Inject the kernel's overflow record into the same read path as real events.
				var pipe [2]int
				if err := syscall.Pipe2(pipe[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK); err != nil {
					t.Fatal(err)
				}
				defer syscall.Close(pipe[1])
				v.watch = &watcher{fd: pipe[0]}
				var data [syscall.SizeofInotifyEvent]byte
				binary.NativeEndian.PutUint32(data[:4], ^uint32(0))
				binary.NativeEndian.PutUint32(data[4:8], syscall.IN_Q_OVERFLOW)
				if _, err := syscall.Write(pipe[1], data[:]); err != nil {
					t.Fatal(err)
				}
				if err := idx.applyEvents(ctx, v, nil); err != nil {
					t.Fatal(err)
				}
				if !v.nextScan.IsZero() {
					t.Fatal("overflow did not request reconciliation")
				}
			} else {
				v.nextScan = time.Now()
			}
			if err := idx.checkVolume(ctx, v, nil, true); err != nil {
				t.Fatal(err)
			}
			if !hasPath(paths(t, env), missed) {
				t.Fatal("reconciliation missed a file without a create event")
			}
			next := createFile(t, filepath.Join(dir, "after-reconcile"))
			if err := idx.applyEvents(ctx, v, nil); err != nil {
				t.Fatal(err)
			}
			if !hasPath(paths(t, env), next) {
				t.Fatal("watch did not resume after reconciliation")
			}
		})
	}
}

func TestReconcileRollsBackWhenRootChanges(t *testing.T) {
	root := t.TempDir()
	env := openIndex(t, filepath.Join(t.TempDir(), "index.db"))
	obsolete := createFile(t, filepath.Join(root, "old"))
	idx := New(env, &config.Config{Volumes: []config.Volume{{Path: root}}})
	ctx := context.Background()
	if err := idx.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(obsolete); err != nil {
		t.Fatal(err)
	}
	added := createFile(t, filepath.Join(root, "new"))
	wrongIdentity, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.reconcile(ctx, idx.volumes[0], nil, wrongIdentity, 0, ""); err == nil {
		t.Fatal("expected root identity check to fail")
	}
	if p := paths(t, env); !hasPath(p, obsolete) || hasPath(p, added) {
		t.Fatalf("failed scan changed records: %v", p)
	}
}

func TestUnmountedRootKeepsRecordsAcrossRestart(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.db")
	env := openIndex(t, db)
	cfg := &config.Config{Volumes: []config.Volume{{Path: root}}}
	idx := New(env, cfg)
	ctx := context.Background()
	file := createFile(t, filepath.Join(root, "from-mounted-drive"))
	if err := idx.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := idx.setState(idx.volumes[0], store.MountPoint); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	underlying := createFile(t, filepath.Join(root, "from-underlying-directory"))
	idx = New(env, cfg)
	if err := idx.Scan(ctx); err == nil {
		t.Fatal("expected unavailable mount")
	}
	if state := rootState(t, env, root); state != store.MountPoint|store.Offline {
		t.Fatalf("unmounted root state = %d", state)
	}
	if p := paths(t, env); !hasPath(p, file) || hasPath(p, underlying) {
		t.Fatalf("unmounted root changed records: %v", p)
	}
}

func TestSearchArtifactsDoNotScheduleWork(t *testing.T) {
	dir := t.TempDir()
	realRoot := createDir(t, filepath.Join(dir, "files"))
	root := filepath.Join(dir, "alias")
	if err := os.Symlink(realRoot, root); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(realRoot, "index.db")
	env := openIndex(t, db)
	cfg := &config.Config{Index: config.Index{Database: db}, Volumes: []config.Volume{{Path: root, Monitor: "fanotify"}}}
	idx := New(env, cfg)
	if err := idx.configure(cfg); err != nil {
		t.Fatal(err)
	}
	v := idx.volumes[0]
	defer v.closeWatch()
	ctx := context.Background()
	if err := idx.checkVolume(ctx, v, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := paths(t, env); len(got) != 1 || got[0] != root {
		t.Fatalf("database artifacts were indexed: %v", got)
	}
	info, err := env.Info()
	if err != nil {
		t.Fatal(err)
	}
	deadline := v.nextScan
	temp := createFile(t, db+"-search-tmp-123")
	if err := os.Rename(temp, db+"-search"); err != nil {
		t.Fatal(err)
	}
	if err := idx.applyEvents(ctx, v, nil); err != nil {
		t.Fatal(err)
	}
	after, err := env.Info()
	if err != nil {
		t.Fatal(err)
	}
	if v.nextScan != deadline || after.LastTxnID != info.LastTxnID {
		t.Fatal("search snapshot caused index work")
	}
}

func TestRunContinuesAfterUnsupportedScanner(t *testing.T) {
	dir := t.TempDir()
	unsupported := createDir(t, filepath.Join(dir, "unsupported"))
	supported := createDir(t, filepath.Join(dir, "supported"))
	file := createFile(t, filepath.Join(supported, "file"))
	db := filepath.Join(dir, "index.db")
	env := openIndex(t, db)
	cfg := &config.Config{Index: config.Index{Database: db}, Volumes: []config.Volume{
		{Path: unsupported, Scanner: "mft"},
		{Path: supported, Scanner: "auto", Monitor: "scheduled"},
	}}
	idx := New(env, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	reported := make(chan error, 1)
	go func() {
		done <- idx.Run(ctx, nil, func(err error) {
			select {
			case reported <- err:
			default:
			}
		})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case err := <-reported:
		if !strings.Contains(err.Error(), unsupported+": mft scanner is not implemented") {
			t.Fatalf("unexpected error: %v", err)
		}
	case err := <-done:
		done <- err
		t.Fatalf("daemon exited early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("scanner error was not reported")
	}
	waitFor(t, func() bool { return hasPath(paths(t, env), file) })
	select {
	case err := <-done:
		done <- err
		t.Fatalf("daemon exited early: %v", err)
	default:
	}
}
