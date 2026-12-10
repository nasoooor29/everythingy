package indexer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

const watchMask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO |
	syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_ONLYDIR

// Each live root has its own queue, including when configured roots overlap.
type watcher struct {
	fd   int
	mu   sync.Mutex
	dirs map[int32]map[string]struct{}
	buf  [64 * 1024]byte
}

func newWatcher() (*watcher, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return &watcher{fd: fd, dirs: make(map[int32]map[string]struct{})}, nil
}

func (w *watcher) close() {
	syscall.Close(w.fd)
}

func (w *watcher) add(path string, fd uintptr) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Watch the same directory inode that the scanner will read.
	wd, err := syscall.InotifyAddWatch(w.fd, "/proc/self/fd/"+strconv.FormatUint(uint64(fd), 10), watchMask)
	if err != nil {
		return err
	}
	dirs := w.dirs[int32(wd)]
	if dirs == nil {
		dirs = make(map[string]struct{})
		w.dirs[int32(wd)] = dirs
	}
	dirs[path] = struct{}{}
	return nil
}

func (w *watcher) removeTree(path string) {
	for wd, dirs := range w.dirs {
		for dir := range dirs {
			if inside(dir, path) {
				delete(dirs, dir)
			}
		}
		if len(dirs) == 0 {
			delete(w.dirs, wd)
			syscall.InotifyRmWatch(w.fd, uint32(wd))
		}
	}
}

func (w *watcher) read(root string) (map[string]bool, bool, error) {
	n, err := syscall.Read(w.fd, w.buf[:])
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	changes, reconcile := w.decode(root, w.buf[:n])
	return changes, reconcile, nil
}

func (w *watcher) decode(root string, data []byte) (map[string]bool, bool) {
	var changes map[string]bool
	for len(data) >= syscall.SizeofInotifyEvent {
		wd := int32(binary.NativeEndian.Uint32(data[:4]))
		mask := binary.NativeEndian.Uint32(data[4:8])
		size := int(binary.NativeEndian.Uint32(data[12:16]))
		data = data[syscall.SizeofInotifyEvent:]
		if mask&syscall.IN_Q_OVERFLOW != 0 || size > len(data) {
			return nil, true
		}
		dirs := w.dirs[wd]
		if mask&(syscall.IN_UNMOUNT|syscall.IN_IGNORED|syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF) != 0 {
			if _, isRoot := dirs[root]; isRoot || mask&syscall.IN_UNMOUNT != 0 {
				return nil, true
			}
			if mask&syscall.IN_IGNORED != 0 {
				delete(w.dirs, wd)
			}
		}
		if name, _, _ := bytes.Cut(data[:size], []byte{0}); len(name) != 0 {
			for dir := range dirs {
				if changes == nil {
					changes = make(map[string]bool)
				}
				path := filepath.Join(dir, string(name))
				changes[path] = changes[path] || mask&syscall.IN_ISDIR != 0
			}
		}
		data = data[size:]
	}
	return changes, len(data) != 0
}
