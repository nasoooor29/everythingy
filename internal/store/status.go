package store

import (
	"bytes"
	"crypto/sha256"
	"os"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

type RootStatus struct {
	Known   bool
	Offline bool
	Entries int
}

// Status reads the most recently committed state without creating a database.
func Status(database string, roots []string) (map[string]RootStatus, error) {
	info, err := os.Stat(database)
	if err != nil {
		return nil, err
	}
	env, err := lmdb.NewEnv()
	if err != nil {
		return nil, err
	}
	defer env.Close()
	if err = env.SetMapSize(max(int64(1<<30), info.Size()*2)); err != nil {
		return nil, err
	}
	if err = env.Open(database, lmdb.NoSubdir|lmdb.Readonly, 0600); err != nil {
		return nil, err
	}
	statuses := make(map[string]RootStatus, len(roots))
	err = env.View(func(tx *lmdb.Txn) error {
		db, err := tx.OpenRoot(0)
		if err != nil {
			return err
		}
		cursor, err := tx.OpenCursor(db)
		if err != nil {
			return err
		}
		defer cursor.Close()
		for _, root := range roots {
			hash := sha256.Sum256([]byte(root))
			var status RootStatus
			key, value, err := cursor.Get(hash[:], nil, lmdb.SetRange)
			for err == nil && bytes.HasPrefix(key, hash[:]) {
				if len(key) == 32 && len(value) == 1 {
					status.Known, status.Offline = true, value[0]&Offline != 0
				} else if len(key) == 64 {
					status.Entries++
				}
				key, value, err = cursor.Get(nil, nil, lmdb.Next)
			}
			if err != nil && !lmdb.IsNotFound(err) {
				return err
			}
			statuses[root] = status
		}
		return nil
	})
	return statuses, err
}
