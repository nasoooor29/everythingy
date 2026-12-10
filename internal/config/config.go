package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Index   Index    `yaml:"index"`
	Volumes []Volume `yaml:"volumes"`
}

type Index struct {
	Database string `yaml:"database"`
	CacheMB  int    `yaml:"cache_mb,omitempty"`
}

type Volume struct {
	Path            string        `yaml:"path"`
	Filesystem      string        `yaml:"filesystem"`
	Scanner         string        `yaml:"scanner,omitempty"`
	Monitor         string        `yaml:"monitor,omitempty"`
	CrossMounts     bool          `yaml:"cross_mounts,omitempty"`
	Exclude         []string      `yaml:"exclude,omitempty"`
	Interval        time.Duration `yaml:"interval,omitempty"`
	Workers         int           `yaml:"workers,omitempty"`
	SkipIfUnmounted bool          `yaml:"skip_if_unmounted,omitempty"`
}

const DefaultInterval = 24 * time.Hour

// Load creates a missing config, then validates it without requiring mounted drives.
func Load(path string) (*Config, error) {
	path, err := absolutePath(path)
	if err != nil {
		return nil, err
	}
	c, err := read(path)
	if os.IsNotExist(err) {
		if err := createDefault(path); err != nil {
			return nil, fmt.Errorf("create config: %w", err)
		}
		return read(path)
	}
	return c, err
}

// Reload reads the existing config without regenerating it during an edit.
func Reload(path string) (*Config, error) {
	path, err := absolutePath(path)
	if err != nil {
		return nil, err
	}
	return read(path)
}

func read(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c := &Config{}
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(c); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("only one YAML document is allowed")
		}
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func createDefault(path string) error {
	volumes, err := DetectVolumes()
	if err != nil {
		return fmt.Errorf("detect volumes: %w", err)
	}
	// Let the loader supply defaults instead of repeating them in the file.
	for i := range volumes {
		if volumes[i].Scanner == "auto" {
			volumes[i].Scanner = ""
		}
		if volumes[i].Monitor == "fanotify" {
			volumes[i].Monitor = ""
		}
		if volumes[i].Workers == 1 {
			volumes[i].Workers = 0
		}
	}
	data, err := yaml.Marshal(Config{
		Index:   Index{Database: "~/.local/share/indexery/index.db"},
		Volumes: volumes,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Exclusive creation preserves a config created by another process meanwhile.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func (c *Config) validate() error {
	var err error
	c.Index.Database, err = absolutePath(c.Index.Database)
	if err != nil {
		return fmt.Errorf("index.database: %w", err)
	}
	if c.Index.CacheMB < 0 {
		return fmt.Errorf("index.cache_mb must be nonnegative")
	}
	if c.Volumes == nil {
		return fmt.Errorf("volumes must be a list")
	}
	seen := make(map[string]bool)
	for i := range c.Volumes {
		v := &c.Volumes[i]
		v.Path, err = absolutePath(v.Path)
		if err != nil {
			return fmt.Errorf("volumes[%d].path: %w", i, err)
		}
		if seen[v.Path] {
			return fmt.Errorf("duplicate volume path %q", v.Path)
		}
		seen[v.Path] = true
		if v.Scanner == "" {
			v.Scanner = "auto"
		}
		switch v.Scanner {
		case "auto", "directory", "mft":
		default:
			return fmt.Errorf("volumes[%d].scanner: unknown scanner %q", i, v.Scanner)
		}
		if v.Monitor == "" {
			v.Monitor = "fanotify"
		}
		switch v.Monitor {
		case "fanotify", "scheduled":
		default:
			return fmt.Errorf("volumes[%d].monitor: unknown monitor %q", i, v.Monitor)
		}
		if v.Interval < 0 {
			return fmt.Errorf("volumes[%d].interval must be nonnegative", i)
		}
		if v.Interval == 0 && v.Monitor == "scheduled" {
			v.Interval = DefaultInterval
		}
		if v.Workers < 0 {
			return fmt.Errorf("volumes[%d].workers must be positive when set", i)
		}
		if v.Workers == 0 {
			v.Workers = 1
		}
		for j, exclude := range v.Exclude {
			v.Exclude[j], err = absolutePath(exclude)
			if err != nil {
				return fmt.Errorf("volumes[%d].exclude[%d]: %w", i, j, err)
			}
		}
	}
	return nil
}

func absolutePath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("expected an absolute path or ~/ path, got %q", path)
	}
	return filepath.Clean(path), nil
}
