package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DetectFilesystem uses mount information so FUSE drivers retain their filesystem name.
func DetectFilesystem(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("volume %q is not a directory", path)
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	defer f.Close()
	return filesystemFromMounts(f, resolved)
}

func filesystemFromMounts(r io.Reader, path string) (string, error) {
	mounts, err := readMounts(r)
	if err != nil {
		return "", err
	}
	best, filesystem := -1, ""
	for _, mount := range mounts {
		if (path == mount.path || strings.HasPrefix(path, strings.TrimSuffix(mount.path, "/")+"/")) && len(mount.path) >= best {
			best, filesystem = len(mount.path), mount.filesystem
		}
	}
	if filesystem == "" {
		return "", fmt.Errorf("no filesystem found for %q", path)
	}
	return filesystem, nil
}

type mountInfo struct {
	id, path, filesystem, source string
}

func readMounts(r io.Reader) ([]mountInfo, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var mounts []mountInfo
	for scanner.Scan() {
		before, after, ok := strings.Cut(scanner.Text(), " - ")
		fields, details := strings.Fields(before), strings.Fields(after)
		if !ok || len(fields) < 6 || len(details) < 3 {
			return nil, fmt.Errorf("invalid mountinfo entry")
		}
		mounts = append(mounts, mountInfo{fields[0], unescape.Replace(fields[4]), details[0], unescape.Replace(details[1])})
	}
	return mounts, scanner.Err()
}

// DetectVolumes discovers mounted storage without probing devices or network shares.
func DetectVolumes() ([]Volume, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return volumesFromMounts(f)
}

func volumesFromMounts(r io.Reader) ([]Volume, error) {
	mounts, err := readMounts(r)
	if err != nil {
		return nil, err
	}
	// Use the last entry for stacked mounts at the same path.
	byPath := make(map[string]mountInfo)
	for _, mount := range mounts {
		byPath[mount.path] = mount
	}
	var volumes []Volume
	for _, mount := range byPath {
		if mount.path != "/" && !storageMount(mount) {
			continue
		}
		v := Volume{Path: mount.path, Filesystem: mount.filesystem, Scanner: "auto", Monitor: "fanotify", Workers: 1}
		if mount.path == "/" {
			v.Exclude = []string{"/proc", "/sys", "/dev", "/run", "/tmp", "/mnt", "/media"}
		} else {
			v.SkipIfUnmounted = true
		}
		volumes = append(volumes, v)
	}
	sort.Slice(volumes, func(i, j int) bool { return volumes[i].Path < volumes[j].Path })
	if len(volumes) == 0 || volumes[0].Path != "/" {
		return nil, fmt.Errorf("root filesystem missing from mountinfo")
	}
	return volumes, nil
}

func storageMount(mount mountInfo) bool {
	for _, prefix := range []string{"/proc", "/sys", "/dev"} {
		if mount.path == prefix || strings.HasPrefix(mount.path, prefix+"/") {
			return false
		}
	}
	switch mount.filesystem {
	case "cifs", "smb3", "nfs", "nfs4", "ceph", "9p", "zfs", "fuse.sshfs", "fuse.rclone", "fuse.mergerfs":
		return true
	}
	// Block-backed mounts include Btrfs subvolumes and NTFS mounted via FUSE.
	// Loop devices commonly hold application images, rather than user drives.
	return strings.HasPrefix(mount.source, "/dev/") && !strings.HasPrefix(mount.source, "/dev/loop")
}

// Mounts maps mount points to kernel mount IDs in the current namespace.
type Mounts map[string]string

// At identifies a volume mounted at path, which may be a symlink to a mount point.
func (m Mounts) At(path string) string {
	if id := m[path]; id != "" {
		return id
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return m[resolved]
}

func MountPaths() (Mounts, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mounts, err := readMounts(f)
	if err != nil {
		return nil, err
	}
	paths := make(Mounts, len(mounts))
	for _, mount := range mounts {
		paths[mount.path] = mount.id
	}
	return paths, nil
}
