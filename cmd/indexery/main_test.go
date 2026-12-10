package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nasoooor29/everythingy/internal/config"
	"github.com/nasoooor29/everythingy/internal/store"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	path, database := filepath.Join(dir, "config.yaml"), filepath.Join(dir, "index.db")
	input := fmt.Sprintf("index:\n  database: %q\nvolumes:\n  - path: %q\n", database, dir)
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-once", "-config", path}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "indexing stopped") || stderr.Len() != 0 {
		t.Fatalf("unexpected output: %s; stderr: %s", &stdout, &stderr)
	}
	if _, err := os.Stat(database); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidConfigDoesNotCreateDatabase(t *testing.T) {
	dir := t.TempDir()
	path, database := filepath.Join(dir, "config.yaml"), filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("index: {database: %q}\n", database)), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := run([]string{"-config", path}, &output, &output); err == nil {
		t.Fatal("expected invalid config error")
	}
	if _, err := os.Stat(database); !os.IsNotExist(err) {
		t.Fatalf("database should not exist: %v", err)
	}
}

func TestRunCreatesMissingConfig(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", explicit), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			path := filepath.Join(home, ".config", "indexery", "config.yaml")
			if explicit {
				path = filepath.Join(home, "custom", "config.yaml")
			}
			c, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			env, err := store.Open(c.Index.Database)
			if err != nil {
				t.Fatal(err)
			}
			env.Close()
			for _, file := range []string{path, filepath.Join(home, ".local/share/indexery/index.db")} {
				if _, err := os.Stat(file); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSearchCLI(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "files")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "My_Config.txt")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, "index.db")
	path := filepath.Join(dir, "config.yaml")
	input := fmt.Sprintf("index:\n  database: %q\nvolumes:\n  - path: %q\n", database, root)
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := run([]string{"-once", "-config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := run([]string{"-config", path, "-search", "config"}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != file+"\n" {
		t.Fatalf("unexpected results: %q", got)
	}
	if err := os.Rename(root, filepath.Join(dir, "offline")); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := run([]string{"-once", "-config", path}, &output, &output); err == nil {
		t.Fatal("expected a scan error for the unavailable root")
	}
	output.Reset()
	if err := run([]string{"-config", path, "-search", "config"}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != file+"\t[offline]\n" {
		t.Fatalf("unexpected offline results: %q", got)
	}
}
