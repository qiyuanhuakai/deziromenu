//go:build linux

package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func TestIdleReturnsMappedPagesAndPreservesReader(t *testing.T) {
	dir := t.TempDir()
	newMap := func(name string) platform.MappedFile {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(32 << 20); err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteAt([]byte{73}, 4096); err != nil {
			t.Fatal(err)
		}
		f.Close()
		m, err := platform.MapFileReadOnly(p)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	s := NewEmptySnapshot(1, 1, 1)
	s.NameIndex = &MappedNameIndex{mf: newMap("names")}
	s.contentMap = newMap("content")
	defer s.Retire()
	e := &Engine{currentSnap: s}
	rss := func() uint64 { return platform.ProcessMemoryStats().WorkingSetBytes }
	touch := func() int {
		sum := 0
		for _, m := range []platform.MappedFile{s.NameIndex.mf, s.contentMap} {
			for i := 0; i < len(m.Data()); i += 4096 {
				sum += int(m.Data()[i])
			}
		}
		return sum
	}
	if touch() != 146 {
		t.Fatal("fixture")
	}
	hot := rss()
	_, id := e.acquireCurrentSnapshot(nil)
	if err := e.discardIdleMappings(); err != nil {
		t.Fatal(err)
	}
	if rss()+(20<<20) < hot {
		t.Fatal("evicted busy mapping")
	}
	s.Release(id)
	result, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, TrimWorkingSet: true})
	if err != nil || !result.WorkingSetTrimmed {
		t.Fatalf("trim: %+v %v", result, err)
	}
	cold := rss()
	t.Logf("64 MiB mapped fixture: RSS %.1f -> %.1f MiB", float64(hot)/(1<<20), float64(cold)/(1<<20))
	if cold+(32<<20) > hot {
		t.Fatal("mapped RSS not released")
	}
	if touch() != 146 {
		t.Fatal("lookup after reclaim")
	}
}
