package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	best, filesystem := -1, ""
	for scanner.Scan() {
		before, after, ok := strings.Cut(scanner.Text(), " - ")
		fields, details := strings.Fields(before), strings.Fields(after)
		if !ok || len(fields) < 6 || len(details) < 3 {
			return "", fmt.Errorf("invalid mountinfo entry")
		}
		mount := unescape.Replace(fields[4])
		if (path == mount || strings.HasPrefix(path, strings.TrimSuffix(mount, "/")+"/")) && len(mount) >= best {
			best, filesystem = len(mount), details[0]
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if filesystem == "" {
		return "", fmt.Errorf("no filesystem found for %q", path)
	}
	return filesystem, nil
}
