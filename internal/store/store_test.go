package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

func TestPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "index.db")
	env, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = env.Update(func(txn *lmdb.Txn) error {
		db, err := txn.OpenRoot(0)
		if err != nil {
			return err
		}
		return txn.Put(db, []byte("path"), []byte("/example/file"), 0)
	})
	closeErr := env.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write: %v; close: %v", err, closeErr)
	}
	env, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	if err := env.View(func(txn *lmdb.Txn) error {
		db, err := txn.OpenRoot(0)
		if err != nil {
			return err
		}
		value, err := txn.Get(db, []byte("path"))
		if err == nil && string(value) != "/example/file" {
			t.Errorf("unexpected persisted value: %q", value)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private database file: %v, %v", info, err)
	}
}

func TestOpenFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if env, err := Open(filepath.Join(path, "index.db")); err == nil {
		env.Close()
		t.Fatal("expected failure when parent is a file")
	}
}
