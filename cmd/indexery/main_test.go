package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nasoooor29/everythingy/cmd/indexery/cmd"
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
	if err := cmd.Execute([]string{"index", "--config", path}, &stdout, &stderr); err != nil {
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
	if err := cmd.Execute([]string{"index", "--config", path}, &output, &output); err == nil {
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
	if err := cmd.Execute([]string{"index", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := cmd.Execute([]string{"search", "config", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != file+"\n" {
		t.Fatalf("unexpected results: %q", got)
	}
	output.Reset()
	if err := cmd.Execute([]string{"status", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), fmt.Sprintf("volume %s: status=online entries=2\n", root); got != want {
		t.Fatalf("status: got %q, want %q", got, want)
	}
	if err := os.Rename(root, filepath.Join(dir, "offline")); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := cmd.Execute([]string{"index", "--config", path}, &output, &output); err == nil {
		t.Fatal("expected a scan error for the unavailable root")
	}
	output.Reset()
	if err := cmd.Execute([]string{"search", "config", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != file+"\t[offline]\n" {
		t.Fatalf("unexpected offline results: %q", got)
	}
	output.Reset()
	if err := cmd.Execute([]string{"status", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), fmt.Sprintf("volume %s: status=offline entries=2\n", root); got != want {
		t.Fatalf("offline status: got %q, want %q", got, want)
	}
}

func TestSearchSortFilterAndOverlappingRoots(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "files")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.TXT", "z.go", "sub/b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	database, path := filepath.Join(dir, "index.db"), filepath.Join(dir, "config.yaml")
	input := fmt.Sprintf("index:\n  database: %q\nvolumes:\n  - path: %q\n  - path: %q\n", database, root, sub)
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := cmd.Execute([]string{"index", "--config", path}, &output, &output); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"SUB/B", "--search-by", "name"}, ""},
		{[]string{"SUB/B", "--search-by", "path", "--ext", "txt", "--sort", "name"}, filepath.Join(sub, "b.txt") + "\n"},
		{[]string{"--ext", "txt", "--sort", "name"}, filepath.Join(root, "a.TXT") + "\n" + filepath.Join(sub, "b.txt") + "\n"},
		{[]string{"--ext", ".txt", "--sort", "path", "--reverse"}, filepath.Join(sub, "b.txt") + "\n" + filepath.Join(root, "a.TXT") + "\n"},
		{[]string{".", "--sort", "extension"}, filepath.Join(root, "z.go") + "\n" + filepath.Join(root, "a.TXT") + "\n" + filepath.Join(sub, "b.txt") + "\n"},
	} {
		output.Reset()
		args := append([]string{"search", "--config", path}, tc.args...)
		if err := cmd.Execute(args, &output, &output); err != nil {
			t.Fatal(err)
		}
		if got := output.String(); got != tc.want {
			t.Fatalf("args %v: got %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestCobraCommands(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "files")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "Example.TXT")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	input := fmt.Sprintf("index:\n  database: %q\nvolumes:\n  - path: %q\n", filepath.Join(dir, "index.db"), root)
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmd.Execute([]string{"index", "--config", path}, &out, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := cmd.Execute([]string{"search", "example", "--ext", "txt", "--sort", "name", "--reverse", "--config", path}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != file+"\n" {
		t.Fatalf("search: %q", out.String())
	}
	out.Reset()
	if err := cmd.Execute([]string{"status", "--config", path}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "status=online entries=2") {
		t.Fatalf("status: %q", out.String())
	}
	out.Reset()
	if err := cmd.Execute([]string{"config", "generate", "--path", path}, &out, &out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != input {
		t.Fatal("generate changed existing config")
	}
	if err := cmd.Execute([]string{"search", "--sort", "invalid", "--config", path}, &out, &out); err == nil {
		t.Fatal("expected invalid sort error")
	}
	if err := cmd.Execute([]string{"index", "extra"}, &out, &out); err == nil {
		t.Fatal("expected argument error")
	}
}

func TestDaemonAndRootValidateConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.yaml")
	if err := os.WriteFile(path, []byte("volumes: invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--config", path}, {"daemon", "--config", path}} {
		var output bytes.Buffer
		if err := cmd.Execute(args, &output, &output); err == nil {
			t.Fatalf("%v: expected invalid config error", args)
		}
	}
}
