package search

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/PowerDNS/lmdb-go/lmdb"
	"github.com/nasoooor29/everythingy/internal/store"
)

const magic = "idxsrch3"
const suffix = "-search"

// Search streams filename matches from a snapshot of the current LMDB transaction.
// The callback may return an error to stop the search.
func Search(database, query string, visit func(string) error) error {
	return SearchResults(database, query, false, func(result Result) error { return visit(result.Path) })
}

type Result struct {
	Path    string
	Offline bool
}

// SearchResults includes the indexed volume's availability with each result.
func SearchResults(database, query string, fullPath bool, visit func(Result) error) error {
	info, err := os.Stat(database)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot identify database")
	}
	env, err := lmdb.NewEnv()
	if err != nil {
		return err
	}
	defer env.Close()
	if err = env.SetMapSize(max(int64(1<<30), info.Size()*2)); err != nil {
		return err
	}
	if err = env.Open(database, lmdb.NoSubdir|lmdb.Readonly, 0600); err != nil {
		return err
	}
	query = strings.ToLower(query)
	return env.View(func(tx *lmdb.Txn) error {
		var header [32]byte
		copy(header[:8], magic)
		binary.LittleEndian.PutUint64(header[8:16], uint64(stat.Dev))
		binary.LittleEndian.PutUint64(header[16:24], stat.Ino)
		binary.LittleEndian.PutUint64(header[24:32], uint64(tx.ID()))
		path := database + suffix
		file, err := os.Open(path)
		if err == nil {
			if !valid(file, header) {
				file.Close()
				file = nil
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if file == nil {
			if err = build(tx, database, path, header); err != nil {
				return err
			}
			file, err = os.Open(path)
			if err != nil {
				return err
			}
			if !valid(file, header) {
				file.Close()
				return fmt.Errorf("search snapshot changed during build; retry")
			}
		}
		defer file.Close()
		reader := bufio.NewReaderSize(file, 256*1024)
		var data []byte
		for {
			record, err := binary.ReadUvarint(reader)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("read search snapshot: %w", err)
			}
			n := record >> 1
			if n > 1<<24 {
				return fmt.Errorf("invalid search snapshot record")
			}
			if cap(data) < int(n) {
				data = make([]byte, int(n))
			} else {
				data = data[:int(n)]
			}
			if _, err = io.ReadFull(reader, data); err != nil {
				return fmt.Errorf("read search snapshot: %w", err)
			}
			match := data
			if !fullPath {
				base := data[bytes.LastIndexByte(data, '/')+1:]
				if len(base) > 0 {
					match = base
				}
			}
			if strings.Contains(strings.ToLower(string(match)), query) {
				if err = visit(Result{Path: string(data), Offline: record&1 != 0}); err != nil {
					return err
				}
			}
		}
	})
}

func valid(f *os.File, header [32]byte) bool {
	var stored [40]byte
	if _, err := io.ReadFull(f, stored[:]); err != nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && bytes.Equal(stored[:32], header[:]) && binary.LittleEndian.Uint64(stored[32:]) == uint64(info.Size())
}

func build(tx *lmdb.Txn, database, destination string, header [32]byte) error {
	f, err := os.CreateTemp(filepath.Dir(destination), filepath.Base(destination)+"-tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	w := bufio.NewWriterSize(f, 256*1024)
	if _, err = w.Write(header[:]); err != nil {
		return err
	}
	if _, err = w.Write(make([]byte, 8)); err != nil {
		return err
	}
	db, err := tx.OpenRoot(0)
	if err != nil {
		return err
	}
	c, err := tx.OpenCursor(db)
	if err != nil {
		return err
	}
	defer c.Close()
	start, end, err := mapping(database)
	if err != nil {
		return err
	}
	var length [binary.MaxVarintLen64]byte
	key, value, err := c.Get(nil, nil, lmdb.First)
	count := 0
	var root [32]byte
	offline := uint64(0)
	for err == nil {
		if len(key) == 32 && len(value) == 1 {
			root = [32]byte(key)
			offline = uint64(value[0] & store.Offline)
			key, value, err = c.Get(nil, nil, lmdb.Next)
			continue
		}
		if len(value) < 16 {
			return fmt.Errorf("invalid index record")
		}
		path := value[16:]
		record := uint64(len(path)) << 1
		if len(key) == 64 && bytes.HasPrefix(key, root[:]) {
			record |= offline
		}
		n := binary.PutUvarint(length[:], record)
		if _, err = w.Write(length[:n]); err != nil {
			return err
		}
		if _, err = w.Write(path); err != nil {
			return err
		}
		count++
		if count%8192 == 0 {
			if err = dropMapping(start, end); err != nil {
				return err
			}
		}
		key, value, err = c.Get(nil, nil, lmdb.Next)
	}
	if !lmdb.IsNotFound(err) {
		return err
	}
	if err = dropMapping(start, end); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], uint64(info.Size()))
	if _, err = f.WriteAt(size[:], 32); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), destination)
}

// Drop already-read LMDB pages from this process while building the snapshot.
func dropMapping(start, end uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_MADVISE, start, end-start, syscall.MADV_DONTNEED)
	if errno != 0 {
		return errno
	}
	return nil
}
func mapping(path string) (uintptr, uintptr, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return 0, 0, err
	}
	resolved = strings.ReplaceAll(resolved, "\n", `\012`)
	data, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		inode, err := strconv.ParseUint(fields[4], 10, 64)
		if err != nil || inode != stat.Ino || fields[2] != "00000000" || !strings.HasSuffix(line, " "+resolved) {
			continue
		}
		var start, end uintptr
		if _, err = fmt.Sscanf(fields[0], "%x-%x", &start, &end); err == nil {
			return start, end, nil
		}
	}
	return 0, 0, fmt.Errorf("LMDB mapping not found")
}
