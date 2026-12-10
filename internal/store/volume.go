package store

import "github.com/PowerDNS/lmdb-go/lmdb"

// Volume state uses the root hash alone as its key. Path keys append a second hash.
const (
	Offline byte = 1 << iota
	MountPoint
)

func VolumeState(tx *lmdb.Txn, db lmdb.DBI, root []byte) (byte, error) {
	value, err := tx.Get(db, root)
	if lmdb.IsNotFound(err) {
		return 0, nil
	}
	if err != nil || len(value) != 1 {
		return 0, err
	}
	return value[0], nil
}
