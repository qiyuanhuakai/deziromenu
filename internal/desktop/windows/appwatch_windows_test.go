//go:build windows

package windows

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Several installers stage a complete tree before moving it into the menu.
// Also replace the Programs directory itself to exercise handle rearming.
func TestWatchAppsReplacedTree(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Programs")
	makeTree := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(path, "Suite"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Suite", "Editor.lnk"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	makeTree(root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan struct{}, 1)
	watchApps(ctx, []string{root}, "", func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})
	wait := func() {
		t.Helper()
		select {
		case <-events:
		case <-time.After(2 * time.Second):
			t.Fatal("missing menu change")
		}
	}
	if err := os.Rename(root, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	wait()
	staging := filepath.Join(dir, "Staging")
	makeTree(staging)
	if err := os.Rename(staging, root); err != nil {
		t.Fatal(err)
	}
	wait()
	if err := os.Remove(filepath.Join(root, "Suite", "Editor.lnk")); err != nil {
		t.Fatal(err)
	}
	wait()
}
