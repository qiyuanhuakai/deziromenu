package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestDZN2DeviceRunsAndMerges(t *testing.T) {
	dir := t.TempDir()
	var inputs []CompactEntryInput
	devices := []uint64{0, 9, 9, 0, 90, 123456789123, 123456789123}
	for i, d := range devices {
		n := string(rune('a'+i)) + ".txt"
		inputs = append(inputs, CompactEntryInput{NativePath: filepath.Join(dir, n), ParentPath: dir, Name: n, DeviceID: d, ObjectID: 5, SizeBytes: 4, ModTimeUnixNano: 1700000000123456789, SourceMask: 1, IdentityStable: true, SizeKnown: true, CaseSensitive: true})
	}
	src := []string{"s"}
	digest, _, e := WriteDZN2Shard(dir, "a.dzn", src, inputs)
	if e != nil {
		t.Fatal(e)
	}
	check := func(file, hash string, b *CompactWalkBuilder) {
		m, e := OpenDZN2Mapped(filepath.Join(dir, file), hash)
		if e != nil {
			t.Fatal(e)
		}
		defer m.Close()
		var scratch []byte
		for i, d := range devices {
			id := uint32(i)
			a := m.MaterializeEntry(id, nil)
			if a.DeviceID != d || a.ObjectID != 5 || !a.FileRef.FileVersion.ModTimeMillis || m.ToCompactInput(id, nil).DeviceID != d {
				t.Fatalf("%d: %+v", i, a)
			}
			if b != nil {
				if i%2 == 0 {
					b.AddFromMapped(m, id, 1, &scratch)
				} else {
					b.AddFromIndexedEntry(&a, 1)
				}
			}
		}
		if m.MaterializeEntry(1, nil).FileRef.OpaqueObjectID != m.MaterializeEntry(2, nil).FileRef.OpaqueObjectID || m.MaterializeEntry(1, nil).FileRef.OpaqueObjectID == m.MaterializeEntry(4, nil).FileRef.OpaqueObjectID {
			t.Fatal("hardlinks or cross-device inode collision")
		}
	}
	b := NewCompactWalkBuilder(0)
	check("a.dzn", digest, b)
	digest, _, e = WriteDZN2ShardFromCompact(dir, "b.dzn", src, b)
	if e != nil {
		t.Fatal(e)
	}
	check("b.dzn", digest, nil)
	var r deviceRuns
	r.add(0, 5)
	r.add(1, 5)
	if len(r) != 16 || !r.valid(2) || r[:15].valid(1) {
		t.Fatal("run bounds")
	}
	r.add(0, 7)
	if r.valid(2) {
		t.Fatal("out of order")
	}
}
func TestDZN2StaleReference(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	must := func(e error) {
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.WriteFile(path, []byte("abcd"), 0600))
	at := time.Unix(1732000000, 123456789)
	must(os.Chtimes(path, at, at))
	id, e := platform.StatFile(path)
	must(e)
	if !id.IdentityStable || id.DeviceID == 0 {
		t.Skip("no file identity")
	}
	for _, legacy := range []bool{false, true} {
		dev := id.DeviceID
		if legacy {
			dev = 0
		}
		digest, _, e := WriteDZN2Shard(dir, "ref.dzn", []string{"s"}, []CompactEntryInput{{NativePath: path, ParentPath: dir, Name: "test.txt", DeviceID: dev, ObjectID: id.ObjectID, SizeBytes: 4, SizeKnown: true, ModTimeUnixNano: id.ModTimeUnixNano, SourceMask: 1, TypeGroup: model.TypeGroupDocument, IdentityStable: true, CaseSensitive: true}})
		must(e)
		m, e := OpenDZN2Mapped(filepath.Join(dir, "ref.dzn"), digest)
		must(e)
		ref := m.MaterializeEntry(0, nil).FileRef
		must(m.Close())
		if legacy && filepath.Separator != '/' {
			continue
		}
		if !platform.MatchesReference(&ref, path, id) {
			t.Fatalf("valid reference rejected (legacy=%v)", legacy)
		}
		replaced := id
		replaced.ObjectID++
		if platform.MatchesReference(&ref, path, replaced) {
			t.Fatal("replaced file accepted")
		}
		changed := id
		changed.ModTimeUnixNano += 1e6
		if platform.MatchesReference(&ref, path, changed) {
			t.Fatal("stale timestamp accepted")
		}
		if !legacy {
			changed = id
			changed.DeviceID++
			if platform.MatchesReference(&ref, path, changed) {
				t.Fatal("mount changed")
			}
		}
	}
}
