package search

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/store"
)

func TestSearchAndRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	update := func(fn func(*lmdb.Txn, lmdb.DBI) error) {
		t.Helper()
		env, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		err = env.Update(func(tx *lmdb.Txn) error {
			db, err := tx.OpenRoot(0)
			if err != nil {
				return err
			}
			return fn(tx, db)
		})
		env.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	put := func(tx *lmdb.Txn, db lmdb.DBI, key, p string) error {
		return tx.Put(db, []byte(key), append(make([]byte, 16), []byte(p)...), 0)
	}
	update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		if err := put(tx, db, "a", "/config/other"); err != nil {
			return err
		}
		if err := put(tx, db, "b", "/a/My_Config.yaml"); err != nil {
			return err
		}
		return put(tx, db, "c", "/b/config\nfile")
	})
	lookup := func(q string) []string {
		t.Helper()
		var result []string
		if err := Search(path, q, func(p string) error { result = append(result, p); return nil }); err != nil {
			t.Fatal(err)
		}
		sort.Strings(result)
		return result
	}
	if got, want := lookup("ConFig"), []string{"/a/My_Config.yaml", "/b/config\nfile"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if err := os.Truncate(path+suffix, 50); err != nil {
		t.Fatal(err)
	}
	if got, want := lookup("config"), []string{"/a/My_Config.yaml", "/b/config\nfile"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after truncated snapshot: got %q want %q", got, want)
	}
	update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		if err := tx.Del(db, []byte("b"), nil); err != nil {
			return err
		}
		return put(tx, db, "d", "/c/CONFIG-new")
	})
	if got, want := lookup("config"), []string{"/b/config\nfile", "/c/CONFIG-new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after update: got %q want %q", got, want)
	}
	if got := lookup("xyz"); len(got) != 0 {
		t.Fatal(got)
	}
}
