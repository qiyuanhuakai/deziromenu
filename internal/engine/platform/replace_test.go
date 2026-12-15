package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstallationLifetime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ctl")
	other := filepath.Join(t.TempDir(), "ctl")
	for _, p := range []string{path, other} {
		if err := os.WriteFile(p, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := watchInstallation(path)
	defer stop()
	c2, stop2 := watchInstallation(path)
	defer stop2()
	different, cancel := watchInstallation(other)
	defer cancel()
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	signalReplacement(path)
	for _, ch := range []<-chan struct{}{ctx.Done(), c2.Done()} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("client not notified")
		}
	}
	if different.Err() != nil {
		t.Fatal("different installation stopped")
	}
	stop()
}
