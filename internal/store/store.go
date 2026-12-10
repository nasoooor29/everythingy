package store

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

// Open stores LMDB at path, with its lock file at path + "-lock".
func Open(path string) (*lmdb.Env, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	env, err := lmdb.NewEnv()
	if err != nil {
		return nil, err
	}
	// This is virtual address space, not an allocation or a cache limit.
	if err = env.SetMapSize(1 << 30); err == nil {
		err = env.Open(path, lmdb.NoSubdir, 0600)
	}
	if err != nil {
		env.Close()
		return nil, fmt.Errorf("open LMDB %q: %w", path, err)
	}
	return env, nil
}
