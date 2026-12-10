package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	path, database := filepath.Join(dir, "config.yaml"), filepath.Join(dir, "index.db")
	input := fmt.Sprintf("index:\n  database: %q\nvolumes:\n  - path: %q\n", database, dir)
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-config", path}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "opened and closed LMDB") || stderr.Len() != 0 {
		t.Fatalf("unexpected output: %s; stderr: %s", &stdout, &stderr)
	}
	if _, err := os.Stat(database); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidConfigDoesNotCreateDatabase(t *testing.T) {
	dir := t.TempDir()
	path, database := filepath.Join(dir, "config.yaml"), filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("index: {database: %q}\nvolumes: []\n", database)), 0600); err != nil {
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
