package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestDZN2CompactBinaryShardFootprintAndLargeSize(t *testing.T) {
	dir := t.TempDir()
	const n = 10449
	entries := make([]CompactEntryInput, 0, n)
	for i := 0; i < n; i++ {
		bucket := fmt.Sprintf(`C:\Workspace\DeziroCorpus\projects\mod-%02d\bucket-%04d`, i%20, i/50)
		name := fmt.Sprintf("report_%05d.pdf", i)
		sz := int64(1024 + (i * 37))
		if i == 0 {
			sz = 5 << 30 // 5 GiB triggers LargeSizeTable overflow!
		}
		entries = append(entries, CompactEntryInput{
			NativePath:      bucket + `\` + name,
			ParentPath:      bucket,
			Name:            name,
			ObjectID:        uint64(10000 + i),
			SizeBytes:       sz,
			ModTimeUnixNano: time.Date(2026, 12, 12, 10, 0, 0, 123000000, time.UTC).UnixNano(),
			TypeGroup:       model.TypeGroupDocument,
			Extension:       "pdf",
			SourceMask:      1,
			SizeKnown:       true,
			IdentityStable:  true,
		})
	}

	sha, sizeBytes, err := WriteDZN2Shard(dir, "test_10k.dzn", []string{"src_1"}, entries)
	if err != nil {
		t.Fatalf("WriteDZN2Shard: %v", err)
	}
	t.Logf("DZN2 10,449-entry shard size: %.2f KiB (%.3f MiB) vs v0.0.1 12.71 MiB",
		float64(sizeBytes)/1024.0, float64(sizeBytes)/(1024.0*1024.0))

	// Target: < 1.5 MiB on disk at 10k entries (was 12.71 MiB in v0.0.1)!
	if sizeBytes > (1536 << 10) {
		t.Fatalf("DZN2 10k shard size %d bytes exceeded 1.5 MiB target", sizeBytes)
	}

	ni, err := OpenDZN2Mapped(filepath.Join(dir, "test_10k.dzn"), sha)
	if err != nil {
		t.Fatalf("OpenDZN2Mapped: %v", err)
	}
	defer ni.Close()

	if ni.Count() != n {
		t.Fatalf("expected %d entries, got %d", n, ni.Count())
	}

	// Verify 5 GiB large size round-tripped losslessly!
	found5GiB := false
	scratch := make([]byte, 0, 512)
	for i := 0; i < ni.Count(); i++ {
		if ni.SizeBytes(uint32(i)) == 5<<30 {
			found5GiB = true
			ent := ni.MaterializeEntry(uint32(i), scratch)
			if ent.Name != "report_00000.pdf" || ent.FileRef.FileVersion.SizeBytes != 5<<30 {
				t.Fatalf("5 GiB entry mismatch: %+v", ent)
			}
			break
		}
	}
	if !found5GiB {
		t.Fatalf("5 GiB large-size entry not found after DZN2 round-trip")
	}

	// Verify zero-copy trigram query works directly over mmap'd DZN2!
	ids, used := ni.Trigrams().Query("report_04200")
	if !used || len(ids) != 1 {
		t.Fatalf("expected 1 trigram hit for report_04200, got ids=%v used=%v", ids, used)
	}
}

func TestDZN2AutoRebuildsLegacyV1ManifestOnStartup(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "upgraded_v2.txt"), []byte("hello"), 0o600)

	// 1. Create a real engine with 1 source and close it.
	eng1, err := Open(Options{StateDir: stateDir, IndexDir: indexDir, DisableWatchers: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = eng1.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = eng1.WaitIdle(ctx)
	_ = eng1.Close()

	// 2. Simulate an existing v0.0.1 legacy manifest (IndexFormatVersion = 1) on disk!
	legacy := GenerationManifest{
		IndexFormatVersion: 1,
		Generation:         1,
		NameShardFile:      "gen_1_names.dzn",
	}
	b, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(indexDir, "manifest.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Re-open engine: MUST detect v1, clean legacy shards, and auto-rebuild to v2 (Spec §17.1 AC-REL-01)!
	eng2, err := Open(Options{StateDir: stateDir, IndexDir: indexDir, DisableWatchers: true})
	if err != nil {
		t.Fatalf("Open on legacy v1 index failed: %v", err)
	}
	defer eng2.Close()
	if err := eng2.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle after v1->v2 upgrade: %v", err)
	}

	// Verify manifest is now v2 and search works cleanly!
	m, err := ReadManifest(indexDir)
	if err != nil || m.IndexFormatVersion != DZN2FormatVersion {
		t.Fatalf("expected upgraded manifest v%d, got m=%+v err=%v", DZN2FormatVersion, m, err)
	}
	ast, _ := query.Parse("upgraded_v2")
	batch := eng2.Search(ctx, model.SearchRequest{RequestID: "u1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 || batch.Items[0].DisplayName != "upgraded_v2.txt" {
		t.Fatalf("expected upgraded_v2.txt after auto-rebuild, got %+v", batch.Items)
	}
	// Verify e.entries working map was released from heap after publish!
	eng2.mu.RLock()
	workingNil := eng2.entries == nil
	eng2.mu.RUnlock()
	if !workingNil {
		t.Fatalf("expected transient working entries map to be nil at rest after publishSnapshot")
	}
	_ = runtime.GOOS
}

func TestDZN2Scaled200kShardFootprintAndQueryLatency(t *testing.T) {
	dir := t.TempDir()
	const n = 200000
	entries := make([]CompactEntryInput, 0, n)
	for i := 0; i < n; i++ {
		bucket := fmt.Sprintf(`C:\Workspace\Scale\proj-%02d\dir-%04d`, i%32, i/50)
		name := fmt.Sprintf("item_%05d.txt", i%50000)
		if i%100 == 0 {
			name = fmt.Sprintf("annual_report_%04d.pdf", i/100)
		}
		entries = append(entries, CompactEntryInput{
			NativePath:      bucket + `\` + name,
			ParentPath:      bucket,
			Name:            name,
			ObjectID:        uint64(100000 + i),
			SizeBytes:       int64(2048 + i%65536),
			ModTimeUnixNano: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC).UnixNano(),
			TypeGroup:       model.TypeGroupDocument,
			Extension:       "txt",
			SourceMask:      1,
			SizeKnown:       true,
			IdentityStable:  true,
		})
	}

	t0 := time.Now()
	sha, sizeBytes, err := WriteDZN2Shard(dir, "scale_200k.dzn", []string{"src_1"}, entries)
	buildDur := time.Since(t0)
	entries = nil
	runtime.GC()
	if err != nil {
		t.Fatalf("WriteDZN2Shard(200k): %v", err)
	}

	ni, err := OpenDZN2Mapped(filepath.Join(dir, "scale_200k.dzn"), sha)
	if err != nil {
		t.Fatalf("OpenDZN2Mapped(200k): %v", err)
	}
	defer ni.Close()

	qStart := time.Now()
	ids, used := ni.Trigrams().Query("annual_report_0100")
	qDur := time.Since(qStart)
	if !used || len(ids) != 1 {
		t.Fatalf("expected 1 hit for annual_report_0100, got ids=%v used=%v", ids, used)
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	t.Logf("DZN2 200k entries: disk=%.2f MiB build=%v query=%v GoHeap=%.2f MiB",
		float64(sizeBytes)/(1024.0*1024.0), buildDur, qDur, float64(ms.HeapAlloc)/(1024.0*1024.0))
	if sizeBytes > (20 << 20) {
		t.Fatalf("200k DZN2 shard size %.2f MiB exceeded 20 MiB", float64(sizeBytes)/(1024.0*1024.0))
	}
}

func TestDZN2PrefixAndDeepPaths(t *testing.T) {
	root := t.TempDir()
	top := filepath.Join(root, "A")
	deep := filepath.Join(top, strings.Repeat("深"+string(filepath.Separator), 90), "leaf.txt")
	paths := []string{top, filepath.Join(root, "A-1"), filepath.Join(root, "A0"), filepath.Join(root, "AA", "sibling"), filepath.Join(top, "a", "child"), deep, filepath.Join(root, "z-last.txt")}
	if runtime.GOOS == "linux" {
		paths = append(paths, filepath.Join(top, "literal\\", "\\"), filepath.Join(top, "a\\b", "x"), filepath.Join(top, "x\xff", "byte"))
	}
	slices.Sort(paths)
	builder := NewCompactWalkBuilder(len(paths))
	for i, path := range paths {
		builder.Add(filepath.Dir(path), filepath.Base(path), uint64(i+1), 0, 0, model.TypeGroupDocument, "", 1, path == top, false, false, true, true, true)
	}
	sha, _, err := WriteDZN2ShardFromCompact(root, "deep.dzn", []string{"one"}, builder)
	if err != nil {
		t.Fatal(err)
	}
	index, err := OpenDZN2Mapped(filepath.Join(root, "deep.dzn"), sha)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	scratch := make([]byte, 0, 1024)
	for i, want := range paths {
		if got := string(index.NativePathInto(uint32(i), scratch)); got != want {
			t.Fatalf("round trip %q != %q", got, want)
		}
		if id, ok := index.FindByNativePath(want, true, scratch); !ok || int(id) != i {
			t.Fatalf("lookup %q = %d, %v", want, id, ok)
		}
	}
	for _, path := range []string{root, top, directoryPrefix(top), filepath.Dir(deep), filepath.Join(root, "missing"), filepath.Join(top, "literal\\")} {
		first, last := index.FindPrefixRange(path, scratch)
		for i, p := range paths {
			if (first <= uint32(i) && uint32(i) < last) != strings.HasPrefix(p, directoryPrefix(path)) {
				t.Fatalf("range %q = [%d,%d) for %q", path, first, last, p)
			}
		}
	}
	if _, ok := index.FindByNativePath(filepath.Join(root, "Z-LAST.txt"), false, scratch); !ok {
		t.Fatal("case-insensitive direct child after nested directory skipped")
	}
	if _, ok := index.FindByNativePath(filepath.Join(root, "leaf.txt"), false, scratch); ok {
		t.Fatal("wrong parent matched")
	}
}
