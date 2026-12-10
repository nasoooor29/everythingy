package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadText(t *testing.T, text string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c, err := loadText(t, "index:\n  database: ~/.local/share/filesearch/index.db\n  cache_mb: 00000\nvolumes:\n  - path: /not-mounted\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Index.Database != filepath.Join(home, ".local/share/filesearch/index.db") || c.Index.CacheMB != 0 {
		t.Fatalf("unexpected index settings: %+v", c.Index)
	}
	v := c.Volumes[0]
	if v.Scanner != "auto" || v.Monitor != "fanotify" || v.Workers != 1 || v.CrossMounts || v.SkipIfUnmounted || v.Filesystem != "" {
		t.Fatalf("unexpected defaults: %+v", v)
	}
}

func TestLoadCreatesMissingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "nested", "config.yaml")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Volumes) < 1 || c.Volumes[0].Path != "/" || c.Volumes[0].Filesystem == "" || c.Volumes[0].Scanner != "auto" || c.Volumes[0].Monitor != "fanotify" || len(c.Volumes[0].Exclude) != 7 {
		t.Fatalf("unexpected generated volumes: %+v", c.Volumes)
	}
	if c.Index.Database != filepath.Join(home, ".local/share/indexery/index.db") {
		t.Fatalf("unexpected database: %s", c.Index.Database)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config permissions: %v", info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"cache_mb:", "scanner:", "monitor:", "workers:", "cross_mounts:", "interval:", "exclude: []", "skip_if_unmounted: false"} {
		if strings.Contains(string(data), field) {
			t.Errorf("generated config contains default field %q", field)
		}
	}
	for _, v := range c.Volumes {
		if v.Scanner != "auto" || v.Monitor != "fanotify" || v.Workers != 1 || v.CrossMounts || v.SkipIfUnmounted != (v.Path != "/") {
			t.Errorf("generated config changed effective settings: %+v", v)
		}
	}
}

func TestLoadPreservesExistingConfig(t *testing.T) {
	for _, input := range []string{
		"index: {database: /tmp/custom.db}\nvolumes: [{path: /custom}]\n",
		"invalid YAML: [",
		"",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		_, _ = Load(path)
		if err := createDefault(path); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != input {
			t.Fatalf("existing config changed: %q, %v", got, err)
		}
	}
}

func TestExample(t *testing.T) {
	path, err := filepath.Abs("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Volumes) != 6 || c.Volumes[1].Scanner != "mft" {
		t.Fatalf("unexpected volumes: %+v", c.Volumes)
	}
	v := c.Volumes[5]
	if v.Monitor != "scheduled" || v.Interval != 48*time.Hour || !v.SkipIfUnmounted || v.Workers != 1 {
		t.Fatalf("unexpected scheduled settings: %+v", v)
	}
}

func TestExplicitSettings(t *testing.T) {
	c, err := loadText(t, "index:\n  database: /tmp/index.db\n  cache_mb: 128\nvolumes:\n  - path: /mnt/D\n    filesystem: ntfs\n    scanner: mft\n    monitor: fanotify\n    workers: 4\n    cross_mounts: true\n    exclude: [/mnt/D/trash]\n")
	if err != nil {
		t.Fatal(err)
	}
	v := c.Volumes[0]
	if c.Index.CacheMB != 128 || v.Filesystem != "ntfs" || v.Scanner != "mft" || v.Monitor != "fanotify" || v.Workers != 4 || !v.CrossMounts || len(v.Exclude) != 1 {
		t.Fatalf("settings were not preserved: %+v", c)
	}
}

func TestScheduledIntervalDefaultsToOneDay(t *testing.T) {
	c, err := loadText(t, "index: {database: /tmp/index.db}\nvolumes: [{path: /mnt, monitor: scheduled}]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Volumes[0].Interval; got != 24*time.Hour {
		t.Fatalf("default interval = %s", got)
	}
}

func TestInvalidConfig(t *testing.T) {
	base := "index:\n  database: /tmp/index.db\nvolumes:\n  - path: /\n"
	cases := map[string]string{
		"empty": "", "missing database": "volumes: [{path: /}]", "missing roots": "index: {database: /tmp/index.db}",
		"relative database": strings.Replace(base, "/tmp/index.db", "index.db", 1),
		"relative root":     strings.Replace(base, "path: /", "path: relative", 1),
		"negative cache":    strings.Replace(base, "  database:", "  cache_mb: -1\n  database:", 1),
		"unknown field":     base + "    typo: true\n", "scanner": base + "    scanner: typo\n",
		"monitor": base + "    monitor: typo\n", "workers": base + "    workers: -1\n",
		"bad interval":      base + "    interval: tomorrow\n",
		"negative interval": base + "    interval: -1h\n", "relative exclude": base + "    exclude: [relative]\n",
		"duplicate root": base + "  - path: /\n", "multiple documents": base + "---\n{}\n",
		"duplicate key": base + "    path: /tmp\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadText(t, input); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
