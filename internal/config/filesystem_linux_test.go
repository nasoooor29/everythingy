package config

import (
	"strings"
	"testing"
)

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
