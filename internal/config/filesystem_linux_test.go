package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestVolumesFromMounts(t *testing.T) {
	mounts := `1 0 0:1 /@ / rw - btrfs /dev/root rw
2 1 0:1 /@home /home rw - btrfs /dev/root rw
3 1 8:1 / /mnt/D rw - ntfs3 /dev/sda1 rw
4 1 8:2 / /mnt/Drive1 rw - ext4 /dev/sdb1 rw
5 1 0:2 / /mnt/share rw - cifs //server/share rw
6 1 0:3 / /mnt/nfs rw - nfs4 server:/share rw
7 1 0:4 / /proc rw - proc proc rw
8 1 0:5 / /tmp rw - tmpfs tmpfs rw
9 1 0:6 / /var/lib/docker/merged rw - overlay overlay rw
10 1 7:0 / /snap/app rw - squashfs /dev/loop0 rw
11 1 8:3 / /run/media/user/space\040drive rw - exfat /dev/sdc1 rw
12 1 0:7 / /run/user/1000/doc rw - fuse.portal portal rw
13 1 8:4 / /dev/bind rw - ext4 /dev/sdd1 rw
14 1 8:5 / /mnt/D rw - fuseblk /dev/sde1 rw
`
	volumes, err := volumesFromMounts(strings.NewReader(mounts))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"/": "btrfs", "/home": "btrfs", "/mnt/D": "fuseblk", "/mnt/Drive1": "ext4", "/mnt/share": "cifs", "/mnt/nfs": "nfs4", "/run/media/user/space drive": "exfat"}
	got := make(map[string]string)
	for i, v := range volumes {
		got[v.Path] = v.Filesystem
		if v.Scanner != "auto" || v.Monitor != "fanotify" || v.Workers != 1 || v.CrossMounts || v.SkipIfUnmounted != (v.Path != "/") {
			t.Errorf("unexpected defaults: %+v", v)
		}
		if i > 0 && volumes[i-1].Path >= v.Path {
			t.Error("volumes are not sorted uniquely")
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}

func TestVolumeDiscoveryErrors(t *testing.T) {
	for _, mounts := range []string{"", "malformed", "1 0 0:1 / /mnt/data rw - ext4 /dev/sda1 rw\n"} {
		if _, err := volumesFromMounts(strings.NewReader(mounts)); err == nil {
			t.Fatalf("expected error for %q", mounts)
		}
	}
}

func TestFilesystemFromMounts(t *testing.T) {
	mounts := "1 0 0:1 / / rw - btrfs /dev/root rw\n" +
		"2 1 0:2 / /mnt/D rw shared:1 - ntfs3 /dev/sdb rw\n" +
		`3 1 0:3 / /mnt/space\040drive rw - cifs //server/share rw` + "\n"
	for path, want := range map[string]string{"/": "btrfs", "/mnt/D/folder": "ntfs3", "/mnt/Drive2": "btrfs", "/mnt/space drive": "cifs"} {
		got, err := filesystemFromMounts(strings.NewReader(mounts), path)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", path, got, err, want)
		}
	}
	if _, err := filesystemFromMounts(strings.NewReader("malformed"), "/"); err == nil {
		t.Fatal("expected malformed mountinfo error")
	}
}

func TestDetectFilesystem(t *testing.T) {
	if got, err := DetectFilesystem(t.TempDir()); err != nil || got == "" {
		t.Fatalf("detection failed: %q, %v", got, err)
	}
}
