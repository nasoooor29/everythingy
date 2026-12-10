package indexer

import (
	"bytes"
	"crypto/sha256"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

func (i *Indexer) update(fn func(*lmdb.Txn, lmdb.DBI) error) error {
	for {
		err := i.env.Update(func(tx *lmdb.Txn) error {
			db, err := tx.OpenRoot(0)
			if err != nil {
				return err
			}
			return fn(tx, db)
		})
		if !lmdb.IsMapFull(err) {
			return err
		}
		info, err := i.env.Info()
		if err != nil {
			return err
		}
		if err := i.env.SetMapSize(info.MapSize * 2); err != nil {
			return err
		}
	}
}

func (i *Indexer) setState(v *volume, state byte) error {
	if state == v.state {
		return nil
	}
	if err := i.update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		return tx.Put(db, v.root[:], []byte{state}, 0)
	}); err != nil {
		return err
	}
	v.state = state
	return nil
}

// Hashes keep long filesystem paths inside LMDB's key size limit.
func pathKey(root [32]byte, path string) [64]byte {
	var key [64]byte
	hash := sha256.Sum256([]byte(path))
	copy(key[:32], root[:])
	copy(key[32:], hash[:])
	return key
}

func putPath(tx *lmdb.Txn, db lmdb.DBI, root [32]byte, generation [16]byte, path string) error {
	key := pathKey(root, path)
	return tx.Put(db, key[:], append(generation[:], path...), 0)
}

func removeStale(tx *lmdb.Txn, db lmdb.DBI, root [32]byte, generation [16]byte, inScope func(string) bool) error {
	c, err := tx.OpenCursor(db)
	if err != nil {
		return err
	}
	defer c.Close()
	k, v, err := c.Get(root[:], nil, lmdb.SetRange)
	for err == nil && bytes.HasPrefix(k, root[:]) {
		if len(k) == 64 && len(v) >= 16 && !bytes.Equal(v[:16], generation[:]) && (inScope == nil || inScope(string(v[16:]))) {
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
}

func (i *Indexer) pruneRoots(roots map[[32]byte]bool) error {
	return i.update(func(tx *lmdb.Txn, db lmdb.DBI) error {
		c, err := tx.OpenCursor(db)
		if err != nil {
			return err
		}
		defer c.Close()
		k, _, err := c.Get(nil, nil, lmdb.First)
		for err == nil {
			if len(k) == 32 || len(k) == 64 {
				root := [32]byte(k[:32])
				if roots[root] {
					// Seek past the whole root, including its largest possible path hash.
					var end [65]byte
					copy(end[:], root[:])
					for n := 32; n < 64; n++ {
						end[n] = 255
					}
					k, _, err = c.Get(end[:], nil, lmdb.SetRange)
					continue
				}
				if err = c.Del(0); err != nil {
					return err
				}
			}
			k, _, err = c.Get(nil, nil, lmdb.Next)
		}
		if lmdb.IsNotFound(err) {
			return nil
		}
		return err
	})
}
