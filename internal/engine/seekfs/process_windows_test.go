package seekfs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceConfigReusedAndReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seekfs.toml")
	off := serviceOptions{}
	on := serviceOptions{roots: []string{filepath.Dir(path)}}
	save := func(o serviceOptions) os.FileInfo {
		t.Helper()
		if err := o.ensureConfig(path); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, o.config()) {
			t.Fatalf("incorrect configuration %s %v", data, err)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	save(off)
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if !save(off).ModTime().Equal(stamp) {
		t.Fatal("unchanged config was written")
	}
	save(on)
	b := on.config()
	b[0] = '!'
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	save(on)
	other := path + ".link"
	if err := os.Link(path, other); err == nil {
		before, err := os.Stat(other)
		if err != nil || os.SameFile(before, save(on)) {
			t.Fatal("unexpected hard link retained")
		}
	}
	save(off)
}
