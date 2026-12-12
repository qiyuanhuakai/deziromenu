package core

import (
	"sort"
	"time"
)

const (
	// Default deferred compaction thresholds for the lightweight in-memory delta overlay (v0.1.2).
	// Watcher events update only this tiny overlay (< 1 MiB) instead of re-hydrating and rewriting
	// the entire DZN2 shard every second.
	defaultDeltaCompactThreshold = 4096
	defaultDeltaCompactQuiet     = 5 * time.Minute

	// deltaDocFlag distinguishes delta overlay entries from base DZN2 docIDs in scoredDoc.
	deltaDocFlag uint32 = 1 << 31
)

// DeltaSnapshot is an immutable, lock-free view of live watcher changes applied on top of a
// base zero-copy DZN2 snapshot. Search queries read base DZN2 (skipping MaskedDocIDs) + Upserts.
type DeltaSnapshot struct {
	BaseGeneration uint64
	Version        uint64
	MaskedDocIDs   map[uint32]struct{}
	Upserts        []*IndexedEntry // deterministically sorted by NativePath
}

// IsMasked reports whether a base DZN2 docID has been deleted or superseded by a newer upsert.
func (d *DeltaSnapshot) IsMasked(docID uint32) bool {
	if d == nil || len(d.MaskedDocIDs) == 0 {
		return false
	}
	_, ok := d.MaskedDocIDs[docID]
	return ok
}

// IsEmpty reports whether this overlay has no masked base docs and no upserts.
func (d *DeltaSnapshot) IsEmpty() bool {
	if d == nil {
		return true
	}
	return len(d.MaskedDocIDs) == 0 && len(d.Upserts) == 0
}

type deletedPathInfo struct {
	path          string
	caseSensitive bool
}

// deltaState holds mutable overlay state protected by Engine.deltaMu.
type deltaState struct {
	baseGen      uint64
	version      uint64
	maskedDocIDs map[uint32]struct{}
	upserts      map[string]*IndexedEntry   // key: OpaqueEntryID
	deletedPaths map[string]deletedPathInfo // key: OpaqueEntryID
	dirtyCount   int
	firstDirty   time.Time
	lastDirty    time.Time
	snap         *DeltaSnapshot
}

func newDeltaState(baseGen uint64) deltaState {
	return deltaState{
		baseGen:      baseGen,
		maskedDocIDs: make(map[uint32]struct{}),
		upserts:      make(map[string]*IndexedEntry),
		deletedPaths: make(map[string]deletedPathInfo),
	}
}

func (d *deltaState) resetLocked(newBaseGen uint64) {
	d.baseGen = newBaseGen
	d.version++
	d.maskedDocIDs = make(map[uint32]struct{})
	d.upserts = make(map[string]*IndexedEntry)
	d.deletedPaths = make(map[string]deletedPathInfo)
	d.dirtyCount = 0
	d.firstDirty = time.Time{}
	d.lastDirty = time.Time{}
	d.snap = nil
}

// rebaseGenerationLocked updates the overlay's base generation when a content-only snapshot
// reuses the exact same DZN2 NameIndex without rewriting or compacting filename docIDs.
func (d *deltaState) rebaseGenerationLocked(newBaseGen uint64) {
	d.baseGen = newBaseGen
	if d.snap != nil {
		cp := *d.snap
		cp.BaseGeneration = newBaseGen
		d.snap = &cp
	}
}

func (d *deltaState) rebuildSnapshotLocked() {
	d.version++
	if len(d.maskedDocIDs) == 0 && len(d.upserts) == 0 {
		d.snap = nil
		return
	}
	maskedCopy := make(map[uint32]struct{}, len(d.maskedDocIDs))
	for id := range d.maskedDocIDs {
		maskedCopy[id] = struct{}{}
	}
	upserts := make([]*IndexedEntry, 0, len(d.upserts))
	for _, ent := range d.upserts {
		upserts = append(upserts, ent)
	}
	sort.Slice(upserts, func(i, j int) bool {
		if upserts[i].FileRef.CurrentNativePath != upserts[j].FileRef.CurrentNativePath {
			return upserts[i].FileRef.CurrentNativePath < upserts[j].FileRef.CurrentNativePath
		}
		return upserts[i].FileRef.OpaqueEntryID < upserts[j].FileRef.OpaqueEntryID
	})
	d.snap = &DeltaSnapshot{
		BaseGeneration: d.baseGen,
		Version:        d.version,
		MaskedDocIDs:   maskedCopy,
		Upserts:        upserts,
	}
}

// DeltaStats returns current lightweight delta overlay metrics for diagnostics and tests.
type DeltaStats struct {
	BaseGeneration uint64
	Upserts        int
	MaskedBaseDocs int
	DirtyCount     int
}
