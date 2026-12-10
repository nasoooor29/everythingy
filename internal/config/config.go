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
	CacheMB  int    `yaml:"cache_mb"`
}

type Volume struct {
	Path            string        `yaml:"path"`
	Filesystem      string        `yaml:"filesystem"`
	Scanner         string        `yaml:"scanner"`
	Monitor         string        `yaml:"monitor"`
	CrossMounts     bool          `yaml:"cross_mounts"`
	Exclude         []string      `yaml:"exclude"`
	Interval        time.Duration `yaml:"interval"`
	Workers         int           `yaml:"workers"`
	SkipIfUnmounted bool          `yaml:"skip_if_unmounted"`
}

// Load validates syntax and values without requiring the configured drives to be mounted.
func Load(path string) (*Config, error) {
	path, err := absolutePath(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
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

func (c *Config) validate() error {
	var err error
	c.Index.Database, err = absolutePath(c.Index.Database)
	if err != nil {
		return fmt.Errorf("index.database: %w", err)
	}
	if c.Index.CacheMB < 0 {
		return fmt.Errorf("index.cache_mb must be nonnegative")
	}
	if len(c.Volumes) == 0 {
		return fmt.Errorf("volumes must contain at least one root")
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
		if v.Interval < 0 || (v.Monitor == "scheduled" && v.Interval == 0) {
			return fmt.Errorf("volumes[%d].interval must be positive for scheduled monitoring and nonnegative otherwise", i)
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
