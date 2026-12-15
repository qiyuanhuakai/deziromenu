package mcpactivity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestManualActivityLifetime(t *testing.T) {
	root := t.TempDir()
	if a := Read(root); len(a.PIDs) > 0 {
		t.Fatal(a)
	}
	if _, e := os.Stat(filepath.Join(root, dirName)); !os.IsNotExist(e) {
		t.Fatal("inspection created files")
	}
	r := new(Reporter)
	defer r.Close()
	first := r.Begin(root)
	second := r.Begin(root)
	if a := Read(root); len(a.PIDs) != 1 || a.PIDs[0] != os.Getpid() || a.Active != 2 {
		t.Fatal(a)
	}
	second(context.Canceled)
	first(context.DeadlineExceeded)
	if a := Read(root); a.Active != 0 || a.Timeouts != 1 || a.Cancelled != 1 || a.LastError != "TIMEOUT" {
		t.Fatal(a)
	}
	r.Begin(root)(errors.New("private-note"))
	if a := Read(root); a.LastError != "MCP_ERROR" {
		t.Fatal(a)
	}
	r.Close()
	if a := Read(root); len(a.PIDs) != 0 {
		t.Fatal("leaked after close")
	}
	r = new(Reporter)
	r.Begin(root)
	r.file.Close()
	r.guard.Release()
	if a := Read(root); len(a.PIDs) != 0 {
		t.Fatal("orphan included")
	}
	files, _ := os.ReadDir(filepath.Join(root, dirName))
	if len(files) != 0 {
		t.Fatal("stale files")
	}
}
