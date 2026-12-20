package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"time"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// getDeltaSnapshot returns the immutable live delta overlay for baseGen (nil if no pending changes).
func (e *Engine) getDeltaSnapshot(baseGen uint64) *DeltaSnapshot {
	e.deltaMu.RLock()
	defer e.deltaMu.RUnlock()
	if e.delta.baseGen != baseGen {
		return nil
	}
	return e.delta.snap
}

// DeltaStats returns lightweight metrics describing the active live delta overlay.
func (e *Engine) DeltaStats() DeltaStats {
	e.deltaMu.RLock()
	defer e.deltaMu.RUnlock()
	return DeltaStats{
		BaseGeneration: e.delta.baseGen,
		Upserts:        len(e.delta.upserts),
		MaskedBaseDocs: len(e.delta.maskedDocIDs),
		DirtyCount:     e.delta.dirtyCount,
	}
}

// ShardPublishCount returns the total number of full DZN2 base shard writes performed by this Engine.
func (e *Engine) ShardPublishCount() uint64 {
	return e.fullPublishes.Load()
}

func (e *Engine) hasPendingDelta() bool {
	e.deltaMu.RLock()
	defer e.deltaMu.RUnlock()
	return e.delta.dirtyCount > 0 || len(e.delta.upserts) > 0 || len(e.delta.maskedDocIDs) > 0
}

const (
	defaultIdleTrimDelay = 15 * time.Second
)

func (e *Engine) touchActivity() {
	e.lastActivityUnix.Store(time.Now().UnixNano())
	e.idleTrimDone.Store(false)
}

// IdleTrimCount returns the number of automatic idle memory trims executed by this Engine.
func (e *Engine) IdleTrimCount() uint64 {
	return e.idleTrimCount.Load()
}

func (e *Engine) hasActiveContentWork() bool {
	e.taskMu.Lock()
	busy := e.contentBusy || e.contentDirtyPublish || len(e.taskOrder) > 0
	e.taskMu.Unlock()
	return busy
}

func (e *Engine) enterScanGCMode() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(100)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(512 << 20)
	}
}

func (e *Engine) leaveScanGCMode() {
	if e.inFlightScans.Load() <= 1 {
		e.applyIdleGCMode()
	}
}

func (e *Engine) applyIdleGCMode() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(256 << 20)
	}
}

func (e *Engine) scheduleAsyncTrim() {
	if e.closed.Load() || e.ctx.Err() != nil {
		return
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		if e.closed.Load() || e.ctx.Err() != nil {
			return
		}
		if e.inFlightScans.Load() == 0 {
			e.applyIdleGCMode()
		}
		if runtime.GOOS != "linux" {
			debug.FreeOSMemory()
		}
		_ = e.discardIdleMappings()
		_ = platform.TrimProcessWorkingSet()
	}()
}

// deltaCompactionLoop quietly compacts accumulated live watcher deltas into a new base DZN2 shard
// only after a quiet period (default 5 minutes). It also runs
// automatic idle memory trimming (default 15s after last search/scan) to keep background RAM lean (v0.1.6).
func (e *Engine) deltaCompactionLoop() {
	defer e.wg.Done()
	interval := 30 * time.Second
	if e.deltaCompactQuiet > 0 && e.deltaCompactQuiet/2 < interval {
		interval = e.deltaCompactQuiet / 2
		if interval < 50*time.Millisecond {
			interval = 50 * time.Millisecond
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Automatic idle memory trim ticker (v0.1.6): keeps steady-state deziromenud RAM tiny
	// even when the user has not explicitly enabled Low-Memory Mode.
	idleDelay := e.idleTrimDelay
	if idleDelay <= 0 {
		idleDelay = defaultIdleTrimDelay
	}
	idleCheckInterval := 5 * time.Second
	if idleDelay/2 < idleCheckInterval {
		idleCheckInterval = idleDelay / 2
	}
	if idleCheckInterval < 25*time.Millisecond {
		idleCheckInterval = 25 * time.Millisecond
	}
	idleTicker := time.NewTicker(idleCheckInterval)
	defer idleTicker.Stop()

	for {
		select {
		case <-e.ctx.Done():
			return
		case <-idleTicker.C:
			if e.idleTrimDone.Load() || e.inFlightScans.Load() > 0 || e.hasActiveContentWork() {
				continue
			}
			lastAct := e.lastActivityUnix.Load()
			if lastAct == 0 || time.Since(time.Unix(0, lastAct)) < idleDelay {
				continue
			}
			curR, oldR := e.ActiveSnapshotReaders()
			if curR > 0 || oldR > 0 {
				continue
			}
			if e.idleTrimDone.CompareAndSwap(false, true) {
				_, _ = e.TrimMemoryWithParams(e.ctx, protocol.MemoryTrimParams{
					ClearCaches:    true,
					TrimWorkingSet: true,
				})
				e.idleTrimCount.Add(1)
			}
		case <-ticker.C:
			// 1. Check deferred quiet-period delta compaction.
			e.deltaMu.RLock()
			shouldCompact := e.delta.dirtyCount > 0 &&
				!e.delta.lastDirty.IsZero() &&
				time.Since(e.delta.lastDirty) >= e.deltaCompactQuiet
			e.deltaMu.RUnlock()
			if shouldCompact && e.inFlightScans.Load() == 0 {
				_ = e.compactDeltaToBase()
			}

			// 2. Check rate-limited watcher overflow reconciliations whose cooldown has elapsed.
			type pendingOverflow struct {
				id  string
				inc uint64
			}
			var toReconcile []pendingOverflow
			e.mu.Lock()
			for id, sr := range e.sources {
				if sr.overflowPending && sr.status.State != model.SourceStatePaused && time.Since(sr.lastFullScan) >= minOverflowRescanCooldown {
					sr.overflowPending = false
					toReconcile = append(toReconcile, pendingOverflow{id: id, inc: sr.source.Incarnation})
				}
			}
			e.mu.Unlock()
			for _, item := range toReconcile {
				e.scanAndReconcileSource(item.id, item.inc, "overflow_reconcile_"+item.id, false)
			}
		}
	}
}

// registerDirectories connects the metadata walk to Linux inotify. The
// watcher already owns the root. Each child is watched before listing it.
func (e *Engine) registerDirectories(src model.Source) func(string) {
	e.mu.RLock()
	var reg platform.DirectoryRegistrar
	if sr := e.sources[src.SourceID]; sr != nil && sr.source.Incarnation == src.Incarnation {
		reg, _ = sr.watcher.(platform.DirectoryRegistrar)
	}
	e.mu.RUnlock()
	return func(dir string) {
		if reg == nil || dir == src.NativeRoot {
			return
		}
		if err := reg.WatchDirectory(dir); err != nil {
			kind := platform.WatchEventError
			if errors.Is(err, platform.ErrWatchLimit) {
				kind = platform.WatchEventLimitReached
				reg = nil
			}
			e.handleWatchEvent(src.SourceID, src.Incarnation, platform.WatchEvent{Kind: kind, Path: dir, Err: err})
		}
	}
}

// Reconcile into a bit per cached record plus a bounded list of actual
// changes. Avoid building two path maps the size of the entire directory.
func (e *Engine) reconcileCachedSourceDelta(sourceID string, inc uint64) {
	e.mu.Lock()
	sr := e.sources[sourceID]
	if sr == nil || sr.source.Incarnation != inc || sr.status.State == model.SourceStatePaused {
		e.mu.Unlock()
		return
	}
	ctx := sr.taskContextLocked(e.ctx)
	src := sr.source
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	rev, epoch := e.policyRevision, e.contentEpoch
	e.mu.Unlock()
	if src.ContentPolicy.Enabled {
		end := e.beginContentBatch()
		defer end()
	}
	rootStat, err := platform.StatFile(src.NativeRoot)
	if err != nil {
		e.markSourceUnavailable(sourceID, inc, err)
		return
	}
	snap, rid := e.acquireCurrentSnapshot(nil)
	if snap == nil {
		return
	}
	ni := snap.NameIndex
	belongs := ni.sourceFilter(sourceID)
	if belongs == nil {
		snap.Release(rid)
		e.scanAndReconcileSource(sourceID, inc, "missing_cache_"+sourceID, false)
		return
	}
	cs := src.FilesystemIdentity.CaseSensitive
	register := e.registerDirectories(src)
	seen := make([]uint64, (ni.Count()+63)/64)
	scratch := make([]byte, 0, 512)
	const changeLimit = 4096
	var changed []string
	var next uint32
	var partial bool
	err = platform.WalkDirectory(ctx, platform.WalkOptions{
		Root: src.NativeRoot, RootDeviceID: rootStat.DeviceID, CrossMountPoints: src.NamePolicy.CrossMountPoints,
		CaseSensitive: cs, LowPriority: true, YieldWarmup: 1024, YieldEvery: 512, YieldSleep: 2 * time.Millisecond,
	}, func(we platform.WalkEntry, werr error) error {
		if werr != nil {
			partial = true
			return nil
		}
		memberships := indexMembership(we.Path, allSources, globalNameEx, globalContentEx, e.protectedPaths)
		if len(memberships) == 0 {
			if we.IsDir && !hasEnabledChildSourceUnder(we.Path, allSources) {
				return platform.ErrSkipDir
			}
			return nil
		}
		if we.IsDir && !we.IsSymlink {
			register(we.Path)
		}
		// ReadDir returns siblings in order, so most lookups are sequential.
		id := next
		hit := int(id) < ni.Count() && string(ni.NativePathInto(id, scratch)) == we.Path
		if !hit {
			id, hit = ni.FindByNativePath(we.Path, cs, scratch)
		}
		if hit {
			next = id + 1
			seen[id/64] |= uint64(1) << (id % 64)
			if belongs(ni.SourceMask(id)) && ni.IsDir(id) == we.IsDir && ni.IsSymlink(id) == we.IsSymlink && ni.IsOffline(id) == we.IsOffline &&
				(we.IsDir || ni.SizeBytes(id) == we.SizeBytes) && modTimeEqualMS(ni.ModTimeUnixNano(id), we.ModTimeUnixNano) {
				// The filename generation can be fully committed while the
				// extractor was interrupted. Check missing documents and ctime
				// during the same walk, without recreating the filename shard.
				if src.ContentPolicy.Enabled && !we.IsDir && !we.IsSymlink && !we.IsOffline {
					cm := EffectiveContentScope(we.Path, allSources, globalContentEx, e.protectedPaths)
					if cm.Eligible && cm.Source.SourceID == sourceID {
						ref := buildIndexedEntryFromWalk(we, memberships, cs).FileRef
						if e.needsDocument(ref.OpaqueEntryID, ref.FileVersion, cm, epoch) {
							e.queueDocument(ctx, documentTask(ref, cm, rev, epoch))
						}
					}
				}
				return nil
			}
		}
		if len(changed) <= changeLimit {
			changed = append(changed, we.Path)
		}
		return nil
	})
	if err == nil && !partial && ctx.Err() == nil {
		for id := uint32(0); int(id) < ni.Count() && len(changed) <= changeLimit; id++ {
			if seen[id/64]&(uint64(1)<<(id%64)) != 0 || !belongs(ni.SourceMask(id)) {
				continue
			}
			scratch = ni.NativePathInto(id, scratch)
			changed = append(changed, string(scratch))
		}
	}
	snap.Release(rid)
	if err != nil || ctx.Err() != nil {
		return
	}
	if len(changed) > changeLimit {
		e.scanAndReconcileSource(sourceID, inc, "offline_changes_"+sourceID, false)
	} else if len(changed) > 0 {
		e.applyPathChanges(sourceID, inc, changed, false, nil)
	}
	if partial {
		e.handleWatchEvent(sourceID, inc, platform.WatchEvent{Kind: platform.WatchEventError, Path: src.NativeRoot, Err: errors.New("some directories were unavailable during startup")})
	}
}

func (e *Engine) isEntryInDelta(opaqueID string) bool {
	e.deltaMu.RLock()
	_, ok := e.delta.upserts[opaqueID]
	e.deltaMu.RUnlock()
	return ok
}

// applyWatchDelta processes coalesced changed paths into the lightweight in-memory delta overlay
// in O(changed paths * log N) — ZERO full-shard re-hydration and ZERO full DZN2 shard rebuilds!
func (e *Engine) applyWatchDelta(sourceID string, inc uint64, paths []string) {
	e.applyPathChanges(sourceID, inc, paths, true, nil)
}

func (e *Engine) applyPathChanges(sourceID string, inc uint64, paths []string, expandNewDirs bool, replaced map[string]struct{}) {
	// The underlying generation can advance between stat and commit. Release
	// that reader, then re-resolve doc ids on the current mapping. A race
	// with a content publish must never discard the only inotify event.
	for e.ctx.Err() == nil && !e.closed.Load() {
		if !e.retryPathChanges(sourceID, inc, paths, expandNewDirs, replaced) {
			return
		}
	}
}

func (e *Engine) retryPathChanges(sourceID string, inc uint64, paths []string, expandNewDirs bool, replaced map[string]struct{}) bool {
	if len(paths) == 0 {
		return false
	}

	e.mu.RLock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		e.mu.RUnlock()
		return false
	}
	src := sr.source
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	polRev := e.policyRevision
	ce := e.contentEpoch
	e.mu.RUnlock()

	cs := src.FilesystemIdentity.CaseSensitive
	snap, rid := e.acquireCurrentSnapshot(nil)
	if snap == nil {
		return false
	}
	defer snap.Release(rid)

	ni := snap.NameIndex
	deltaSnap := e.getDeltaSnapshot(snap.Generation)
	scratch := make([]byte, 0, 512)

	type deltaDelete struct {
		path      string
		opaqueID  string
		baseDocID uint32
		hasBase   bool
		subStart  uint32
		subEnd    uint32
	}
	type deltaUpsert struct {
		entry     *IndexedEntry
		baseDocID uint32
		hasBase   bool
	}

	var deletes []deltaDelete
	var upserts []deltaUpsert
	var toExtract []contentTask

	for _, rawPath := range paths {
		if rawPath == "" {
			continue
		}
		p := filepath.Clean(rawPath)
		if !platform.PathUnderRoot(p, src.NativeRoot, cs) {
			continue
		}

		// Skip paths excluded by protected dirs / global exclusions / source exclusions immediately.
		memberships := indexMembership(p, allSources, globalNameEx, globalContentEx, e.protectedPaths)

		fid, serr := platform.StatFile(p)
		if serr != nil {
			if os.IsNotExist(serr) || len(memberships) == 0 {
				opaqueID := platform.ComputeOpaqueEntryID(defaultDomainID, []byte(p), cs)
				var baseDocID uint32
				var hasBase bool
				var subStart, subEnd uint32
				if ni != nil {
					baseDocID, hasBase = ni.FindByNativePath(p, cs, scratch)
					subStart, subEnd = ni.FindPrefixRange(p, scratch)
				}
				deletes = append(deletes, deltaDelete{
					path:      p,
					opaqueID:  opaqueID,
					baseDocID: baseDocID,
					hasBase:   hasBase,
					subStart:  subStart,
					subEnd:    subEnd,
				})
			}
			continue
		}

		if len(memberships) == 0 {
			// Path exists on disk but is now excluded: mask any prior entry.
			opaqueID := platform.ComputeOpaqueEntryID(defaultDomainID, []byte(p), cs)
			var baseDocID uint32
			var hasBase bool
			if ni != nil {
				baseDocID, hasBase = ni.FindByNativePath(p, cs, scratch)
			}
			if hasBase {
				deletes = append(deletes, deltaDelete{
					path:      p,
					opaqueID:  opaqueID,
					baseDocID: baseDocID,
					hasBase:   true,
				})
			}
			continue
		}

		ent := buildIndexedEntryFromStat(p, fid, memberships, cs)
		var baseDocID uint32
		var hasBase bool
		if ni != nil {
			baseDocID, hasBase = ni.FindByNativePath(p, cs, scratch)
		}
		_, replacedDir := replaced[p]
		masked := hasBase && deltaSnap.IsMasked(baseDocID)
		if replacedDir && hasBase {
			// A replacement can occupy the old path within one debounce
			// window. Mask the original descendants before adding new ones.
			start, end := ni.FindPrefixRange(p, scratch)
			deletes = append(deletes, deltaDelete{path: p, opaqueID: ent.FileRef.OpaqueEntryID, baseDocID: baseDocID, hasBase: true, subStart: start, subEnd: end})
		}
		// Skip no-op notifications where size/mtime/kind/flags are already identical in base DZN2
		// (Windows commonly emits duplicate FILE_ACTION_MODIFIED / ATTRIBUTES events with no metadata change).
		if hasBase && ni != nil && !masked && !replacedDir &&
			ni.IsDir(baseDocID) == ent.FileRef.IsDir &&
			(!fid.IdentityStable || ni.ObjectID(baseDocID) == fid.ObjectID && ni.DeviceID(baseDocID) == fid.DeviceID) &&
			ni.IsSymlink(baseDocID) == ent.FileRef.IsSymlink &&
			ni.IsOffline(baseDocID) == ent.FileRef.IsOffline &&
			(ent.FileRef.IsDir || ni.SizeBytes(baseDocID) == ent.FileRef.FileVersion.SizeBytes) &&
			modTimeEqualMS(ni.ModTimeUnixNano(baseDocID), ent.FileRef.FileVersion.ModTimeUnixNano) &&
			!e.isEntryInDelta(ent.FileRef.OpaqueEntryID) {
			if !fid.IsDir && !fid.IsSymlink && !ent.FileRef.IsOffline {
				cm := EffectiveContentScope(p, allSources, globalContentEx, e.protectedPaths)
				if cm.Eligible && e.needsDocument(ent.FileRef.OpaqueEntryID, ent.FileRef.FileVersion, cm, ce) {
					e.enqueueContentTask(documentTask(ent.FileRef, cm, polRev, ce))
				}
			}
			continue
		}
		upserts = append(upserts, deltaUpsert{
			entry:     ent,
			baseDocID: baseDocID,
			hasBase:   hasBase,
		})

		// If a brand-new or renamed-in directory appeared (not previously in base DZN2 AND not already
		// tracked in the live delta overlay), walk ONLY that new subtree ONCE so files moved inside it
		// become searchable immediately without re-walking on subsequent directory-mtime notifications!
		if expandNewDirs && fid.IsDir && !fid.IsSymlink && (replacedDir || (!hasBase || masked) && !e.isEntryInDelta(ent.FileRef.OpaqueEntryID)) {
			_ = platform.WalkDirectory(e.ctx, platform.WalkOptions{
				Root:             p,
				RootDeviceID:     fid.DeviceID,
				CrossMountPoints: src.NamePolicy.CrossMountPoints,
				CaseSensitive:    cs,
			}, func(we platform.WalkEntry, werr error) error {
				if werr != nil || we.Path == p {
					return nil
				}
				if platform.IsVirtualOrExcludedMount(we.Path) {
					if we.IsDir {
						return platform.ErrSkipDir
					}
					return nil
				}
				m := indexMembership(we.Path, allSources, globalNameEx, globalContentEx, e.protectedPaths)
				if len(m) == 0 {
					if we.IsDir && !hasEnabledChildSourceUnder(we.Path, allSources) {
						return platform.ErrSkipDir
					}
					return nil
				}
				subEnt := buildIndexedEntryFromWalk(we, m, cs)
				var sDoc uint32
				var sHas bool
				if ni != nil {
					sDoc, sHas = ni.FindByNativePath(we.Path, cs, scratch)
				}
				upserts = append(upserts, deltaUpsert{entry: subEnt, baseDocID: sDoc, hasBase: sHas})
				if we.IsSymlink && we.IsDir {
					return platform.ErrSkipDir
				}
				return nil
			})
		}
	}

	if len(deletes) == 0 && len(upserts) == 0 {
		return false
	}

	// Verify incarnation, policy, and pause fencing before committing to delta overlay + content queue.
	e.mu.Lock()
	curSR, ok := e.sources[sourceID]
	if !ok || curSR.source.Incarnation != inc || curSR.status.State == model.SourceStatePaused {
		if ok && curSR.source.Incarnation == inc {
			curSR.pausedDirty = true
		}
		e.mu.Unlock()
		return false
	}
	e.deltaMu.Lock()
	if e.delta.baseGen != snap.Generation || e.policyRevision != polRev {
		e.deltaMu.Unlock()
		e.mu.Unlock()
		return true
	}

	contentRemoved := false
	drop := func(id string) {
		if e.dropContentLocked(id) {
			contentRemoved = true
		}
	}
	for _, del := range deletes {
		drop(del.opaqueID)
		// Inotify emits a single event when a whole subtree moves outside
		// the root. Remove the associated documents, not only the parent.
		for d := del.subStart; d < del.subEnd && len(e.contentDocs) > 0; d++ {
			if ni.IsDir(d) {
				continue
			}
			scratch = ni.NativePathInto(d, scratch)
			drop(platform.ComputeOpaqueEntryID(defaultDomainID, scratch, cs))
		}
	}

	for _, up := range upserts {
		ent := up.entry
		if ent.FileRef.IsDir || ent.FileRef.IsSymlink || ent.FileRef.IsOffline {
			drop(ent.FileRef.OpaqueEntryID)
			continue
		}
		cm := EffectiveContentScope(ent.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
		if !cm.Eligible {
			drop(ent.FileRef.OpaqueEntryID)
			continue
		}
		entryID := ent.FileRef.OpaqueEntryID
		needExtract := false
		if prevDoc, ok := e.contentDocs[entryID]; !ok {
			needExtract = true
		} else if prevDoc.SourceVersion.SizeBytes != ent.FileRef.FileVersion.SizeBytes ||
			prevDoc.SourceVersion.ModTimeUnixNano != ent.FileRef.FileVersion.ModTimeUnixNano ||
			prevDoc.SourceVersion.ChangeTimeUnixNano != ent.FileRef.FileVersion.ChangeTimeUnixNano ||
			prevDoc.ProfileHash != cm.ProfileHash ||
			!documentCurrent(prevDoc, cm, ce) {
			e.markContentDocStaleLocked(prevDoc)
			needExtract = true
		}
		if needExtract {
			toExtract = append(toExtract, contentTask{
				entryOpaqueID:     entryID,
				fileRef:           ent.FileRef,
				nativePath:        ent.FileRef.CurrentNativePath,
				allowedRoot:       cm.AllowedRoot,
				sourceID:          cm.Source.SourceID,
				sourceIncarnation: cm.Source.Incarnation,
				policyRevision:    polRev,
				contentEpoch:      ce,
				profileHash:       cm.ProfileHash,
				policy:            cm.Source.ContentPolicy,
			})
		}
	}

	// Apply changes into the tiny in-memory delta overlay (O(changed), < 1 MiB RAM).
	shouldCompact := false
	now := time.Now().UTC()
	didMutate := false
	for _, del := range deletes {
		affected := del.hasBase || del.subStart < del.subEnd
		if del.hasBase {
			e.delta.maskedDocIDs[del.baseDocID] = struct{}{}
		}
		for d := del.subStart; d < del.subEnd; d++ {
			e.delta.maskedDocIDs[d] = struct{}{}
		}
		if _, hadUpsert := e.delta.upserts[del.opaqueID]; hadUpsert {
			delete(e.delta.upserts, del.opaqueID)
			affected = true
		}
		// Also prune any previously-upserted children under a deleted directory.
		for id, uent := range e.delta.upserts {
			if platform.PathUnderRoot(uent.FileRef.CurrentNativePath, del.path, uent.CaseSensitive) {
				drop(id)
				delete(e.delta.upserts, id)
				e.delta.deletedPaths[id] = deletedPathInfo{path: uent.FileRef.CurrentNativePath, caseSensitive: uent.CaseSensitive}
				affected = true
			}
		}
		if affected {
			if del.hasBase || del.subStart < del.subEnd {
				e.delta.deletedPaths[del.opaqueID] = deletedPathInfo{path: del.path, caseSensitive: cs}
			}
			e.delta.dirtyCount++
			didMutate = true
		}
	}
	for _, up := range upserts {
		id := up.entry.FileRef.OpaqueEntryID
		if prev, ok := e.delta.upserts[id]; ok &&
			prev.FileRef.IsDir == up.entry.FileRef.IsDir &&
			prev.FileRef.IsSymlink == up.entry.FileRef.IsSymlink &&
			prev.FileRef.IsOffline == up.entry.FileRef.IsOffline &&
			(up.entry.FileRef.IsDir || prev.FileRef.FileVersion.SizeBytes == up.entry.FileRef.FileVersion.SizeBytes) &&
			modTimeEqualMS(prev.FileRef.FileVersion.ModTimeUnixNano, up.entry.FileRef.FileVersion.ModTimeUnixNano) {
			continue
		}
		if up.hasBase {
			e.delta.maskedDocIDs[up.baseDocID] = struct{}{}
		}
		delete(e.delta.deletedPaths, id)
		e.delta.upserts[id] = up.entry
		e.delta.dirtyCount++
		didMutate = true
	}
	if didMutate {
		if e.delta.firstDirty.IsZero() {
			e.delta.firstDirty = now
		}
		e.delta.lastDirty = now
		e.delta.rebuildSnapshotLocked()
		if e.deltaCompactThreshold > 0 && e.delta.dirtyCount >= e.deltaCompactThreshold {
			shouldCompact = true
		}
	}
	e.deltaMu.Unlock()

	curSR.status.LastSyncTime = &now
	curSR.status.CheckpointTime = &now
	if curSR.status.State == model.SourceStateCatchingUp {
		curSR.status.State = model.SourceStateReady
		curSR.status.Reason = ""
	}
	e.mu.Unlock()

	for _, t := range toExtract {
		e.enqueueContentTask(t)
	}
	e.touchActivity()
	if contentRemoved {
		e.snippetCache.Clear()
		_ = e.publishSnapshot()
	}

	if shouldCompact {
		_ = e.compactDeltaToBase()
	}
	return false
}

// compactDeltaToBase merges the lightweight in-memory delta overlay into a new zero-copy DZN2
// base shard using pointer-free CompactWalkBuilder (never hydrating map[string]*IndexedEntry).
func (e *Engine) compactDeltaToBase() error { return e.compactNames(false) }

func (e *Engine) compactNames(remapSources bool) error {
	e.publishMu.Lock()
	defer e.publishMu.Unlock()

	e.snapMu.RLock()
	baseSnap := e.currentSnap
	if baseSnap == nil {
		e.snapMu.RUnlock()
		return nil
	}
	rid, ok := baseSnap.Acquire(nil)
	e.snapMu.RUnlock()
	if !ok {
		return nil
	}
	defer baseSnap.Release(rid)

	e.deltaMu.RLock()
	if e.delta.baseGen != baseSnap.Generation || !remapSources && (len(e.delta.upserts) == 0 && len(e.delta.maskedDocIDs) == 0 && e.delta.dirtyCount == 0) {
		e.deltaMu.RUnlock()
		return nil
	}
	capturedDirtyCount := e.delta.dirtyCount
	masked := make(map[uint32]struct{}, len(e.delta.maskedDocIDs))
	for k := range e.delta.maskedDocIDs {
		masked[k] = struct{}{}
	}
	compactedUpserts := make(map[string]*IndexedEntry, len(e.delta.upserts))
	upserts := make([]*IndexedEntry, 0, len(e.delta.upserts))
	for id, ent := range e.delta.upserts {
		compactedUpserts[id] = ent
		upserts = append(upserts, ent)
	}
	compactedDeletes := make(map[string]deletedPathInfo, len(e.delta.deletedPaths))
	for id, info := range e.delta.deletedPaths {
		compactedDeletes[id] = info
	}
	e.deltaMu.RUnlock()

	e.mu.RLock()
	sourceList := make([]string, 0, len(e.sources))
	for id, sr := range e.sources {
		if !activeSource(sr.source) {
			continue
		}
		sourceList = append(sourceList, id)
	}
	sort.Strings(sourceList)
	table := makeSourceTable(sourceList)
	polRev := e.policyRevision
	ce := e.contentEpoch
	nextGen := e.generation + 1
	e.mu.RUnlock()

	ni := baseSnap.NameIndex
	baseCount := 0
	if ni != nil {
		baseCount = ni.Count()
	}

	remap := table.remap(ni, "")
	if len(sourceList) == 0 {
		baseCount = 0
		upserts = nil
	}
	builder := NewCompactWalkBuilder(baseCount + len(upserts))
	parentScratch := make([]byte, 0, 512)
	for docID := uint32(0); int(docID) < baseCount; docID++ {
		if _, skip := masked[docID]; skip {
			continue
		}
		newMask := remap(ni.SourceMask(docID))
		if newMask == 0 {
			continue
		}
		builder.AddFromMapped(ni, docID, newMask, &parentScratch)
	}
	for _, ent := range upserts {
		mask := table.encode(ent.FileRef.SourceMemberships, "")
		if mask == 0 {
			continue
		}
		builder.AddFromIndexedEntry(ent, mask)
	}

	nameFile := fmt.Sprintf("gen_%d_names.dzn", nextGen)
	nameSHA, nameBytes, err := writeDZN2ShardFromCompact(e.indexDir, nameFile, table, builder)
	nameCount := builder.Len()
	builder = nil
	if err != nil {
		return err
	}
	// Open freshly written & Sync()'d shard without redundant full-file SHA-256 re-hash (v0.1.6).
	nameIndex, err := OpenDZN2Mapped(filepath.Join(e.indexDir, nameFile), "")
	if err != nil {
		return err
	}

	// Reuse existing content shard directly during delta compaction.
	contentFile := baseSnap.ContentShardFile
	contentSHA := baseSnap.ContentShardSHA256
	var contentMap platform.MappedFile
	var contentView *MappedTrigramView
	contentDocs := baseSnap.ContentDocs
	var contentBytes int64
	if contentFile != "" {
		contentMap, contentView, err = openContentShardMapped(filepath.Join(e.indexDir, contentFile), contentSHA, nil)
		if err != nil {
			_ = nameIndex.Close()
			return err
		}
		contentBytes = contentMap.Size()
	}

	manifest := GenerationManifest{
		IndexFormatVersion: DZN2FormatVersion,
		SeekfsBaseline:     model.SeekfsBaseline,
		ForkVersion:        model.ForkVersion,
		Generation:         nextGen,
		PolicyRevision:     polRev,
		ContentEpoch:       ce,
		NameShardFile:      nameFile,
		NameShardSHA256:    nameSHA,
		NameEntryCount:     nameCount,
		ContentShardFile:   contentFile,
		ContentShardSHA256: contentSHA,
		ContentDocCount:    len(contentDocs),
		PublishedAt:        time.Now().UTC(),
	}
	if err := WriteManifestAtomically(e.indexDir, manifest); err != nil {
		_ = nameIndex.Close()
		if contentMap != nil {
			_ = contentMap.Close()
		}
		return err
	}

	newSnap := &Snapshot{
		Generation:         nextGen,
		PolicyRevision:     polRev,
		ContentEpoch:       ce,
		NameIndex:          nameIndex,
		NameTrigrams:       nameIndex.Trigrams(),
		ContentDocs:        contentDocs,
		ContentTrigrams:    contentView,
		ContentShardFile:   contentFile,
		ContentShardSHA256: contentSHA,
		contentMap:         contentMap,
		diskBytes:          nameBytes + contentBytes,
		activeCancel:       make(map[uint64]func()),
	}
	newSnap.refs.Store(1)

	e.mu.Lock()
	e.generation = nextGen
	e.currentNameShard = nameFile
	e.currentNameSHA256 = nameSHA
	e.currentNameCount = nameCount
	e.mu.Unlock()

	e.swapSnapshotAndPruneDelta(newSnap, compactedUpserts, compactedDeletes, capturedDirtyCount)
	e.fullPublishes.Add(1)
	e.compactions.Add(1)
	e.nameQueryCache.Clear()

	totalDisk := nameBytes + contentBytes
	e.snapMu.RLock()
	if e.oldSnap != nil {
		totalDisk += e.oldSnap.DiskBytes()
	}
	e.snapMu.RUnlock()
	e.indexDisk.Store(totalDisk)

	e.pruneOldShardFiles(nextGen, nameFile, contentFile)
	e.touchActivity()

	if nameCount >= 500 {
		e.scheduleAsyncTrim()
	}
	return nil
}

func (e *Engine) swapSnapshotAndResetDelta(newSnap *Snapshot, _ uint64) {
	e.swapSnapshotAndPruneDelta(newSnap, nil, nil, 0)
}

// swapSnapshotPreserveDelta swaps currentSnap when a content-only publish reuses the exact same
// base DZN2 NameIndex, keeping the live watcher delta overlay intact under the new generation.
func (e *Engine) swapSnapshotPreserveDelta(newSnap *Snapshot) {
	e.snapMu.Lock()
	if e.oldSnap != nil {
		e.oldSnap.CancelActiveReaders()
		e.oldSnap.Retire()
		e.oldSnap = nil
	}
	prev := e.currentSnap
	e.currentSnap = newSnap
	if prev != nil {
		if prev.ActiveReaders() > 0 {
			e.oldSnap = prev
			prev.Retire()
		} else {
			prev.Retire()
		}
	}
	e.deltaMu.Lock()
	e.snapMu.Unlock()
	e.delta.rebaseGenerationLocked(newSnap.Generation)
	e.deltaMu.Unlock()
}

func (e *Engine) swapSnapshotAndPruneDelta(
	newSnap *Snapshot,
	compactedUpserts map[string]*IndexedEntry,
	compactedDeletes map[string]deletedPathInfo,
	compactedDirtyCount int,
) {
	e.snapMu.Lock()
	if e.oldSnap != nil {
		e.oldSnap.CancelActiveReaders()
		e.oldSnap.Retire()
		e.oldSnap = nil
	}
	prev := e.currentSnap
	e.currentSnap = newSnap
	if prev != nil {
		if prev.ActiveReaders() > 0 {
			e.oldSnap = prev
			prev.Retire()
		} else {
			prev.Retire()
		}
	}
	e.deltaMu.Lock()
	e.snapMu.Unlock()
	if compactedUpserts == nil && compactedDeletes == nil {
		e.delta.resetLocked(newSnap.Generation)
	} else {
		// Prune only the exact upsert/delete versions that were compacted into newSnap;
		// preserve any truly newer concurrent watcher edits rebased onto newSnap!
		for id, origPtr := range compactedUpserts {
			if curPtr, ok := e.delta.upserts[id]; ok && curPtr == origPtr {
				delete(e.delta.upserts, id)
			}
		}
		for id := range compactedDeletes {
			delete(e.delta.deletedPaths, id)
		}
		if e.delta.dirtyCount > compactedDirtyCount {
			e.delta.dirtyCount -= compactedDirtyCount
		} else {
			e.delta.dirtyCount = 0
		}
		e.delta.baseGen = newSnap.Generation
		newMasked := make(map[uint32]struct{})
		if newSnap.NameIndex != nil && (len(e.delta.upserts) > 0 || len(e.delta.deletedPaths) > 0) {
			scratch := make([]byte, 0, 512)
			for _, ent := range e.delta.upserts {
				if id, ok := newSnap.NameIndex.FindByNativePath(ent.FileRef.CurrentNativePath, ent.CaseSensitive, scratch); ok {
					newMasked[id] = struct{}{}
				}
			}
			for _, del := range e.delta.deletedPaths {
				if id, ok := newSnap.NameIndex.FindByNativePath(del.path, del.caseSensitive, scratch); ok {
					newMasked[id] = struct{}{}
				}
				subStart, subEnd := newSnap.NameIndex.FindPrefixRange(del.path, scratch)
				for d := subStart; d < subEnd; d++ {
					newMasked[d] = struct{}{}
				}
			}
		}
		e.delta.maskedDocIDs = newMasked
		if len(e.delta.upserts) == 0 && len(e.delta.maskedDocIDs) == 0 {
			e.delta.dirtyCount = 0
			e.delta.firstDirty = time.Time{}
			e.delta.lastDirty = time.Time{}
		}
		e.delta.rebuildSnapshotLocked()
	}
	e.deltaMu.Unlock()
}

const (
	scanProgressEmitInterval = 200 * time.Millisecond
	scanProgressEmitEntries  = 1000
)

// newScanProgressReporter returns a throttled callback that updates sr.status.Counts.Scanned
// and broadcasts live EventIndexStatus + EventJobProgress every 250ms or 2,000 entries (v0.1.4).
func (e *Engine) newScanProgressReporter(
	sourceID string,
	inc uint64,
	jobID string,
	effectiveMode model.SourceMode,
	counts *model.IndexCounts,
) func(force bool) {
	var lastEmit time.Time
	var lastScanned int64
	return func(force bool) {
		if counts == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() &&
			counts.Scanned-lastScanned < scanProgressEmitEntries &&
			now.Sub(lastEmit) < scanProgressEmitInterval {
			return
		}
		lastEmit = now
		lastScanned = counts.Scanned

		var st model.IndexStatus
		var snapCounts model.IndexCounts
		publish := false
		e.mu.Lock()
		if sr, ok := e.sources[sourceID]; ok && sr.source.Incarnation == inc && sr.status.State != model.SourceStatePaused {
			preservedExtracted := sr.status.Counts.Extracted
			preservedTruncated := sr.status.Counts.Truncated
			sr.status.State = model.SourceStateScanning
			sr.status.Stage = model.IndexStageScanning
			sr.status.Mode = effectiveMode
			sr.status.RequestedMode = sr.source.Mode
			sr.status.Counts = *counts
			sr.status.Counts.Extracted = preservedExtracted
			sr.status.Counts.Truncated = preservedTruncated
			st = sr.status
			snapCounts = sr.status.Counts
			publish = true
		}
		e.mu.Unlock()

		if publish {
			e.publishEvent(protocol.EventIndexStatus, st)
			e.publishEvent(protocol.EventJobProgress, protocol.JobProgressEvent{
				JobID:    jobID,
				SourceID: sourceID,
				Kind:     "scan",
				Done:     false,
				Counts:   snapCounts,
			})
		}
	}
}

// walkDirCompact streams an entire directory tree into a pointer-free CompactWalkBuilder using
// batched OS directory enumeration (zero per-file CreateFileW on Windows) and cooperative CPU pacing.
func (e *Engine) walkDirCompact(
	ctx context.Context,
	startDir string,
	src model.Source,
	rootDev uint64,
	allSources []model.Source,
	globalNameEx, globalContentEx []string,
	out *CompactWalkBuilder,
	counts *model.IndexCounts,
	lowPriority bool,
	onProgress func(),
) error {
	if ctx == nil {
		ctx = e.ctx
	}
	cs := src.FilesystemIdentity.CaseSensitive
	singleSource := len(allSources) == 1 && allSources[0].SourceID == src.SourceID
	opts := platform.WalkOptions{
		Root:             startDir,
		RootDeviceID:     rootDev,
		CrossMountPoints: src.NamePolicy.CrossMountPoints,
		CaseSensitive:    cs,
		LowPriority:      lowPriority,
		YieldWarmup:      2048,
		YieldEvery:       512,
		YieldSleep:       1 * time.Millisecond,
	}

	register := e.registerDirectories(src)
	return platform.WalkDirectory(ctx, opts, func(we platform.WalkEntry, err error) error {
		if err != nil {
			if counts != nil {
				counts.Inaccessible++
			}
			return nil
		}
		if counts != nil {
			counts.Scanned++
			if onProgress != nil && counts.Scanned&127 == 0 {
				onProgress()
			}
		}
		p := we.Path
		if platform.IsVirtualOrExcludedMount(p) {
			if counts != nil {
				counts.Excluded++
			}
			if we.IsDir {
				return platform.ErrSkipDir
			}
			return nil
		}
		for _, prot := range e.protectedPaths {
			if prot != "" && platform.PathUnderRoot(p, prot, platform.DefaultCaseSensitive()) {
				if counts != nil {
					counts.Excluded++
				}
				if we.IsDir {
					return platform.ErrSkipDir
				}
				return nil
			}
		}

		// Do not cross mount boundaries unless explicitly allowed (Spec IDX-001).
		if p != src.NativeRoot && !src.NamePolicy.CrossMountPoints && we.DeviceID != 0 && !platform.SameFilesystem(rootDev, we.DeviceID) {
			if counts != nil {
				counts.Excluded++
			}
			if we.IsDir {
				return platform.ErrSkipDir
			}
			return nil
		}

		if singleSource && src.NamePolicy.Enabled {
			// The common single filename source needs no membership slice.
			if matchesAnyExclude(p, src.NativeRoot, src.NamePolicy.ExcludePaths, src.NamePolicy.ExcludeGlobs, cs) ||
				matchesAnyGlob(p, src.NativeRoot, globalNameEx, cs) {
				if counts != nil {
					counts.Excluded++
				}
				if we.IsDir {
					return platform.ErrSkipDir
				}
				return nil
			}
		} else {
			memberships := indexMembership(p, allSources, globalNameEx, globalContentEx, e.protectedPaths)
			if len(memberships) == 0 {
				if counts != nil {
					counts.Excluded++
				}
				if we.IsDir && !hasEnabledChildSourceUnder(p, allSources) {
					return platform.ErrSkipDir
				}
				return nil
			}

		}

		if we.IsDir && !we.IsSymlink {
			register(p)
		}
		cls := query.ClassifyFile(we.Name, we.IsDir)
		idx := out.Add(
			we.ParentPath,
			we.Name,
			we.ObjectID,
			we.SizeBytes,
			we.ModTimeUnixNano,
			cls.TypeGroup,
			cls.CompoundExt,
			1, // Multi-source membership is resolved under the publication lock.
			we.IsDir,
			we.IsSymlink,
			we.IsOffline,
			we.SizeKnown,
			we.IdentityStable,
			cs,
		)

		out.records[idx].DeviceIdx = out.internDevice(we.DeviceID)
		if we.IsSymlink && we.IsDir {
			return platform.ErrSkipDir
		}
		return nil
	})
}

// publishCompactScan writes a compact walk directly to DZN2 without hydrating map[string]*IndexedEntry.
func (e *Engine) publishCompactScan(
	ctx context.Context,
	sourceID string,
	inc uint64,
	walkedSource model.Source,
	walkBuilder *CompactWalkBuilder,
	walkedSingleSource bool,
	counts model.IndexCounts,
	effectiveMode model.SourceMode,
	fallbackReason string,
	jobID string,
) {
	e.publishMu.Lock()

	e.mu.Lock()
	curSR, ok := e.sources[sourceID]
	if ctx.Err() != nil || !ok || curSR.source.Incarnation != inc || !reflect.DeepEqual(curSR.source.NamePolicy, walkedSource.NamePolicy) || !curSR.source.NamePolicy.Enabled && !reflect.DeepEqual(curSR.source.ContentPolicy, walkedSource.ContentPolicy) {
		e.mu.Unlock()
		e.publishMu.Unlock()
		return
	}
	if curSR.status.State == model.SourceStatePaused {
		e.mu.Unlock()
		e.publishMu.Unlock()
		return
	}

	latestSources := e.sourceSliceLocked()
	latestNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	latestContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	latestPolRev := e.policyRevision
	latestCE := e.contentEpoch
	contentEnabled := curSR.source.ContentPolicy.Enabled

	sourceList := make([]string, 0, len(latestSources))
	for _, s := range latestSources {
		sourceList = append(sourceList, s.SourceID)
	}
	sort.Strings(sourceList)
	table := makeSourceTable(sourceList)
	nextGen := e.generation + 1
	e.mu.Unlock()

	// Determine whether walkBuilder can be written directly (single-source fast path = zero extra copies!)
	// or needs merging with entries belonging to other sources in the existing base snapshot.
	finalBuilder := walkBuilder
	if len(sourceList) > 1 || !walkedSingleSource {
		e.snapMu.RLock()
		prevSnap := e.currentSnap
		var rid uint64
		var hasPrev bool
		if prevSnap != nil {
			rid, hasPrev = prevSnap.Acquire(nil)
		}
		e.snapMu.RUnlock()

		var deltaSnap *DeltaSnapshot
		if hasPrev {
			deltaSnap = e.getDeltaSnapshot(prevSnap.Generation)
		}

		merged := NewCompactWalkBuilder(walkBuilder.Len() + 1024)
		seenCanon := make(map[string]int, walkBuilder.Len())
		pathBuf := make([]byte, 0, 512)

		// 1. Add all freshly walked records (recomputing exact multi-source mask against latestSources).
		for i := range walkBuilder.records {
			rec := &walkBuilder.records[i]
			pPath := walkBuilder.dirs[rec.ParentIdx]
			nb := walkBuilder.nameBytes(rec)
			fullPath := buildNativePathInto(pPath, walkBuilder.dirSep[rec.ParentIdx], nb, pathBuf)
			pathBuf = fullPath
			fullStr := string(fullPath)
			m := indexMembership(fullStr, latestSources, latestNameEx, latestContentEx, e.protectedPaths)
			if len(m) == 0 {
				continue
			}
			mask := table.encode(m, "")
			cs := rec.Flags&dzn2FlagCaseSensitive != 0
			canon := platform.CanonicalComparePath(fullStr, cs)
			if idx, dup := seenCanon[canon]; dup {
				merged.records[idx].SourceMask = table.union(merged.records[idx].SourceMask, mask)
				continue
			}
			idx := merged.Add(
				pPath,
				string(nb),
				rec.ObjectID,
				rec.SizeBytes,
				rec.ModTimeUnixNano,
				byteToTypeGroup[rec.TypeGroup],
				walkBuilder.exts[rec.ExtIdx],
				mask,
				rec.Flags&dzn2FlagIsDir != 0,
				rec.Flags&dzn2FlagIsSymlink != 0,
				rec.Flags&dzn2FlagIsOffline != 0,
				rec.Flags&dzn2FlagSizeKnown != 0,
				rec.Flags&dzn2FlagIdentityStable != 0,
				cs,
			)
			merged.records[idx].DeviceIdx = merged.internDevice(walkBuilder.device(rec.DeviceIdx))
			seenCanon[canon] = idx
		}

		// 2. Preserve entries from OTHER sources in previous base snapshot + delta overlay.
		if hasPrev && prevSnap.NameIndex != nil {
			ni := prevSnap.NameIndex
			remap := table.remap(ni, sourceID)
			parentScratch := make([]byte, 0, 512)
			for docID := uint32(0); int(docID) < ni.Count(); docID++ {
				if deltaSnap != nil && deltaSnap.IsMasked(docID) {
					continue
				}
				otherMask := remap(ni.SourceMask(docID))
				if otherMask == 0 {
					continue
				}
				fullBytes := ni.NativePathInto(docID, pathBuf)
				pathBuf = fullBytes
				fullStr := string(fullBytes)
				canon := platform.CanonicalComparePath(fullStr, ni.CaseSensitive(docID))
				if idx, dup := seenCanon[canon]; dup {
					merged.records[idx].SourceMask = table.union(merged.records[idx].SourceMask, otherMask)
					continue
				}
				idx := merged.AddFromMapped(ni, docID, otherMask, &parentScratch)
				seenCanon[canon] = idx
			}
			if deltaSnap != nil {
				for _, uent := range deltaSnap.Upserts {
					otherMask := table.encode(uent.FileRef.SourceMemberships, sourceID)
					if otherMask == 0 {
						continue
					}
					canon := platform.CanonicalComparePath(uent.FileRef.CurrentNativePath, uent.CaseSensitive)
					if idx, dup := seenCanon[canon]; dup {
						merged.records[idx].SourceMask = table.union(merged.records[idx].SourceMask, otherMask)
						continue
					}
					idx := merged.AddFromIndexedEntry(uent, otherMask)
					seenCanon[canon] = idx
				}
			}
		}
		if hasPrev {
			prevSnap.Release(rid)
		}
		seenCanon = nil
		walkBuilder = nil
		finalBuilder = merged
	}

	// Compute indexed count for this source directly from finalBuilder.
	belongs := sourceFilter(table.ids, table.sets, sourceID)
	var indexedForSource int64
	for i := range finalBuilder.records {
		if belongs(finalBuilder.records[i].SourceMask) {
			indexedForSource++
		}
	}
	counts.Indexed = indexedForSource

	// Broadcast "committing" stage BEFORE writing the DZN2 shard so UI clearly shows
	// shard commit progress instead of appearing frozen at the final scanned count (v0.1.6).
	var commitSt model.IndexStatus
	publishCommit := false
	e.mu.Lock()
	if curSR, ok := e.sources[sourceID]; ok && curSR.source.Incarnation == inc && curSR.status.State != model.SourceStatePaused {
		curSR.status.State = model.SourceStateScanning
		curSR.status.Stage = model.IndexStageCommitting
		curSR.status.Mode = effectiveMode
		curSR.status.Counts.Scanned = counts.Scanned
		curSR.status.Counts.Indexed = counts.Indexed
		commitSt = curSR.status
		publishCommit = true
	}
	e.mu.Unlock()
	if publishCommit {
		e.publishEvent(protocol.EventIndexStatus, commitSt)
	}

	// Write DZN2 shard directly from pointer-free builder using single-pass buffered SHA-256!
	nameFile := fmt.Sprintf("gen_%d_names.dzn", nextGen)
	nameSHA, nameBytes, pubErr := writeDZN2ShardFromCompact(e.indexDir, nameFile, table, finalBuilder)
	nameCount := finalBuilder.Len()
	finalBuilder = nil
	walkBuilder = nil

	var nameIndex *MappedNameIndex
	if pubErr == nil {
		// Skip redundant full-file SHA-256 re-read/page-fault on the shard we just wrote & Sync()'d!
		nameIndex, pubErr = OpenDZN2Mapped(filepath.Join(e.indexDir, nameFile), "")
	}

	// Reuse current content shard if present.
	e.snapMu.RLock()
	var contentFile, contentSHA string
	var contentDocs []ContentRecord
	if e.currentSnap != nil {
		contentDocs = e.currentSnap.ContentDocs
		contentFile = e.currentSnap.ContentShardFile
		contentSHA = e.currentSnap.ContentShardSHA256
	}
	e.snapMu.RUnlock()

	var contentMap platform.MappedFile
	var contentView *MappedTrigramView
	var contentBytes int64
	if pubErr == nil && contentFile != "" {
		contentMap, contentView, pubErr = openContentShardMapped(filepath.Join(e.indexDir, contentFile), contentSHA, nil)
		if pubErr == nil && contentMap != nil {
			contentBytes = contentMap.Size()
		}
	}

	if pubErr == nil {
		manifest := GenerationManifest{
			IndexFormatVersion: DZN2FormatVersion,
			SeekfsBaseline:     model.SeekfsBaseline,
			ForkVersion:        model.ForkVersion,
			Generation:         nextGen,
			PolicyRevision:     latestPolRev,
			ContentEpoch:       latestCE,
			NameShardFile:      nameFile,
			NameShardSHA256:    nameSHA,
			NameEntryCount:     nameCount,
			ContentShardFile:   contentFile,
			ContentShardSHA256: contentSHA,
			ContentDocCount:    len(contentDocs),
			PublishedAt:        time.Now().UTC(),
		}
		pubErr = WriteManifestAtomically(e.indexDir, manifest)
	}

	if pubErr != nil {
		if nameIndex != nil {
			_ = nameIndex.Close()
		}
		if contentMap != nil {
			_ = contentMap.Close()
		}
	} else {
		newSnap := &Snapshot{
			Generation:         nextGen,
			PolicyRevision:     latestPolRev,
			ContentEpoch:       latestCE,
			NameIndex:          nameIndex,
			NameTrigrams:       nameIndex.Trigrams(),
			ContentDocs:        contentDocs,
			ContentTrigrams:    contentView,
			ContentShardFile:   contentFile,
			ContentShardSHA256: contentSHA,
			contentMap:         contentMap,
			diskBytes:          nameBytes + contentBytes,
			activeCancel:       make(map[uint64]func()),
		}
		newSnap.refs.Store(1)

		e.mu.Lock()
		e.generation = nextGen
		e.currentNameShard = nameFile
		e.currentNameSHA256 = nameSHA
		e.currentNameCount = nameCount
		e.entries = nil
		e.publishedEntriesSeq = e.entriesDirtySeq
		e.mu.Unlock()

		e.swapSnapshotAndResetDelta(newSnap, 0)
		e.fullPublishes.Add(1)
		e.nameQueryCache.Clear()

		totalDisk := nameBytes + contentBytes
		e.snapMu.RLock()
		if e.oldSnap != nil {
			totalDisk += e.oldSnap.DiskBytes()
		}
		e.snapMu.RUnlock()
		e.indexDisk.Store(totalDisk)
		e.pruneOldShardFiles(nextGen, nameFile, contentFile)
	}

	e.publishMu.Unlock()

	// Enqueue content extraction tasks directly from mmap'd NameIndex ONLY if ContentPolicy is enabled.
	if pubErr == nil && contentEnabled {
		counts.NotLocal = e.queueSnapshotDocuments(ctx, sourceID, latestSources, latestContentEx, latestPolRev, latestCE)
	}

	// Update source status to Ready ONLY AFTER publish completes!
	e.mu.Lock()
	if curSR, ok := e.sources[sourceID]; ctx.Err() == nil && ok && curSR.source.Incarnation == inc {
		now := time.Now().UTC()
		preservedExtracted := curSR.status.Counts.Extracted
		preservedTruncated := curSR.status.Counts.Truncated
		curSR.lastFullScan = now
		curSR.overflowPending = false
		curSR.hasDiskCache = pubErr == nil
		if pubErr == nil {
			curSR.lastReadyUnix = now.Unix()
		}
		counts.PendingExtract = e.pendingDocuments(sourceID)
		curSR.status.Counts = counts
		curSR.status.Counts.Extracted = preservedExtracted
		curSR.status.Counts.Truncated = preservedTruncated
		curSR.status.Mode = effectiveMode
		curSR.status.RequestedMode = curSR.source.Mode
		curSR.status.FallbackReason = fallbackReason
		curSR.status.Generation = e.generation
		curSR.status.LastSyncTime = &now
		curSR.status.CheckpointTime = &now
		if pubErr != nil {
			curSR.status.State = model.SourceStateError
			curSR.status.Stage = ""
			curSR.status.ErrorCode = model.ErrInternal
			curSR.status.Reason = pubErr.Error()
		} else if curSR.status.State != model.SourceStateDegraded && curSR.status.State != model.SourceStatePaused {
			curSR.status.State = model.SourceStateReady
			curSR.refreshContentStageLocked()
			curSR.status.Reason = ""
			curSR.status.ErrorCode = ""
		}
		curSR.status.Coverage = model.Coverage{
			Complete: counts.Inaccessible == 0 && curSR.status.State == model.SourceStateReady,
			State:    model.CoverageComplete,
		}
		if counts.Inaccessible > 0 || curSR.status.State == model.SourceStateDegraded {
			curSR.status.Coverage.State = model.CoveragePartialSourceError
		}
		if pubErr == nil {
			// Persist the last successful scan for immediate access on restart.
			_ = e.saveStateLocked()
		}
		e.publishEvent(protocol.EventIndexStatus, curSR.status)
	}
	e.mu.Unlock()
	e.publishEvent(protocol.EventJobProgress, protocol.JobProgressEvent{
		JobID:    jobID,
		SourceID: sourceID,
		Kind:     "scan",
		Done:     true,
		Counts:   counts,
	})
	e.touchActivity()

	// Run GC + FreeOSMemory + TrimProcessWorkingSet asynchronously AFTER broadcasting Ready
	// so UI flips to Ready instantaneously without blocking on GC/working-set trim (v0.1.6)!
	if pubErr == nil && nameCount >= 500 {
		e.scheduleAsyncTrim()
	}
}

// Stream work directly from the read-only filename mapping and overlay.
// Never retain a Go object per document or hold e.mu for the entire scan.
func (e *Engine) queueSnapshotDocuments(ctx context.Context, sourceID string, sources []model.Source, exclude []string, rev, epoch uint64) (notLocal int64) {
	snap, rid := e.acquireCurrentSnapshot(nil)
	if snap == nil {
		return 0
	}
	defer snap.Release(rid)
	end := e.beginContentBatch()
	defer end()
	delta := e.getDeltaSnapshot(snap.Generation)
	ni := snap.NameIndex
	scratch := make([]byte, 0, 512)
	// A small document can finish before this producer returns. Announce
	// the first real task before handing it to the worker. A transiently
	// empty bounded queue during the walk does not mean the job is done.
	var streaming *sourceRuntime
	defer func() {
		if streaming != nil {
			e.mu.Lock()
			streaming.contentScheduling = false
			e.mu.Unlock()
		}
	}()
	queue := func(ref model.FileRef, cm ContentEffectiveMatch) {
		if !e.needsDocument(ref.OpaqueEntryID, ref.FileVersion, cm, epoch) {
			return
		}
		task := documentTask(ref, cm, rev, epoch)
		if streaming == nil {
			e.mu.Lock()
			if ctx.Err() != nil || !e.taskValidLocked(task) {
				e.mu.Unlock()
				return
			}
			streaming = e.sources[sourceID]
			streaming.contentScheduling = true
			st := &streaming.status
			if st.State == model.SourceStateReady || st.State == model.SourceStateScanning && st.Stage == model.IndexStageCommitting {
				st.Stage = model.IndexStageExtracting
				st.Generation = e.generation
				e.publishEvent(protocol.EventIndexStatus, *st)
			}
			e.mu.Unlock()
		}
		e.queueDocument(ctx, task)
	}
	if ni != nil {
		belongs := ni.sourceFilter(sourceID)
		for id := uint32(0); belongs != nil && int(id) < ni.Count(); id++ {
			if ctx.Err() != nil {
				return
			}
			if delta.IsMasked(id) || !belongs(ni.SourceMask(id)) || ni.IsDir(id) || ni.IsSymlink(id) {
				continue
			}
			scratch = ni.NativePathInto(id, scratch)
			p := unsafe.String(unsafe.SliceData(scratch), len(scratch))
			cm := EffectiveContentScope(p, sources, exclude, e.protectedPaths)
			if !cm.Eligible || cm.Source.SourceID != sourceID {
				continue
			}
			if ni.IsOffline(id) {
				notLocal++
				continue
			}
			queue(ni.MaterializeEntry(id, scratch).FileRef, cm)
		}
	}
	if delta != nil {
		for _, ent := range delta.Upserts {
			if ctx.Err() != nil {
				return
			}
			if ent == nil || ent.FileRef.IsDir || ent.FileRef.IsSymlink || !containsString(ent.FileRef.SourceMemberships, sourceID) {
				continue
			}
			cm := EffectiveContentScope(ent.FileRef.CurrentNativePath, sources, exclude, e.protectedPaths)
			if !cm.Eligible || cm.Source.SourceID != sourceID {
				continue
			}
			if ent.FileRef.IsOffline {
				notLocal++
				continue
			}
			queue(ent.FileRef, cm)
		}
	}
	return
}

func buildIndexedEntryFromStat(p string, fid platform.FileIdentity, memberships []string, cs bool) *IndexedEntry {
	rawBytes := []byte(p)
	opaqueEntryID := platform.ComputeOpaqueEntryID(defaultDomainID, rawBytes, cs)
	opaqueObjID := platform.ComputeOpaqueObjectID(defaultDomainID, fid, rawBytes, cs)
	name := filepath.Base(p)
	parent := filepath.Dir(p)
	cls := query.ClassifyFile(name, fid.IsDir && !fid.IsSymlink)
	return &IndexedEntry{
		ObjectID: fid.ObjectID, DeviceID: fid.DeviceID,
		FileRef: model.FileRef{
			IndexDomainID:          defaultDomainID,
			OpaqueObjectID:         opaqueObjID,
			OpaqueEntryID:          opaqueEntryID,
			IdentityStable:         fid.IdentityStable,
			SourceMemberships:      memberships,
			CurrentNativePath:      p,
			CurrentNativePathBytes: rawBytes,
			FileVersion: model.FileVersion{
				SizeBytes:          fid.SizeBytes,
				SizeKnown:          fid.SizeKnown,
				ModTimeUnixNano:    fid.ModTimeUnixNano,
				ChangeTimeUnixNano: fid.ChangeTimeUnixNano,
			},
			IsDir:     fid.IsDir && !fid.IsSymlink,
			IsSymlink: fid.IsSymlink,
			IsOffline: fid.IsOffline,
		},
		Name:          name,
		NameFold:      FoldMatchKey(name),
		ParentPath:    parent,
		PathFold:      FoldMatchKey(p),
		TypeGroup:     cls.TypeGroup,
		Extension:     cls.CompoundExt,
		CaseSensitive: cs,
	}
}

func buildIndexedEntryFromWalk(we platform.WalkEntry, memberships []string, cs bool) *IndexedEntry {
	rawBytes := []byte(we.Path)
	fid := platform.FileIdentity{
		DeviceID:       we.DeviceID,
		ObjectID:       we.ObjectID,
		IdentityStable: we.IdentityStable,
	}
	opaqueEntryID := platform.ComputeOpaqueEntryID(defaultDomainID, rawBytes, cs)
	opaqueObjID := platform.ComputeOpaqueObjectID(defaultDomainID, fid, rawBytes, cs)
	cls := query.ClassifyFile(we.Name, we.IsDir)
	return &IndexedEntry{
		ObjectID: we.ObjectID, DeviceID: we.DeviceID,
		FileRef: model.FileRef{
			IndexDomainID:          defaultDomainID,
			OpaqueObjectID:         opaqueObjID,
			OpaqueEntryID:          opaqueEntryID,
			IdentityStable:         we.IdentityStable,
			SourceMemberships:      memberships,
			CurrentNativePath:      we.Path,
			CurrentNativePathBytes: rawBytes,
			FileVersion: model.FileVersion{
				SizeBytes:          we.SizeBytes,
				SizeKnown:          we.SizeKnown,
				ModTimeUnixNano:    we.ModTimeUnixNano,
				ChangeTimeUnixNano: we.ChangeTimeUnixNano,
			},
			IsDir:     we.IsDir,
			IsSymlink: we.IsSymlink,
			IsOffline: we.IsOffline,
		},
		Name:          we.Name,
		NameFold:      FoldMatchKey(we.Name),
		ParentPath:    we.ParentPath,
		PathFold:      FoldMatchKey(we.Path),
		TypeGroup:     cls.TypeGroup,
		Extension:     cls.CompoundExt,
		CaseSensitive: cs,
	}
}

func buildNativePathInto(parent string, sep byte, name []byte, dst []byte) []byte {
	dst = dst[:0]
	dst = append(dst, parent...)
	if len(name) == 0 || (len(name) == 1 && name[0] == sep) {
		return dst
	}
	if len(dst) > 0 && dst[len(dst)-1] != sep {
		dst = append(dst, sep)
	}
	dst = append(dst, name...)
	return dst
}

// isWatchPathExcluded performs an O(1) exclusion filter right in handleWatchEvent so noisy
// excluded paths (e.g. WinSxS, AppData\Local\Temp, engine index dir) never even queue a delta!
func (e *Engine) isWatchPathExcludedLocked(p string, sr *sourceRuntime) bool {
	if p == "" {
		return true
	}
	if platform.IsVirtualOrExcludedMount(p) {
		return true
	}
	for _, prot := range e.protectedPaths {
		if prot != "" && platform.PathUnderRoot(p, prot, platform.DefaultCaseSensitive()) {
			return true
		}
	}
	cs := sr.source.FilesystemIdentity.CaseSensitive
	if matchesAnyExclude(p, sr.source.NativeRoot, sr.source.NamePolicy.ExcludePaths, sr.source.NamePolicy.ExcludeGlobs, cs) ||
		matchesAnyGlob(p, sr.source.NativeRoot, e.globalNameExcludeGlobs, cs) {
		// Check if an enabled child source explicitly re-includes this path.
		for _, other := range e.sources {
			if other.source.SourceID == sr.source.SourceID || !other.source.NamePolicy.Enabled {
				continue
			}
			if platform.PathUnderRoot(p, other.source.NativeRoot, other.source.FilesystemIdentity.CaseSensitive) {
				return false
			}
		}
		return true
	}
	return false
}

// modTimeEqualMS compares two Unix nanosecond timestamps at millisecond precision
// (matching DZN2's stored modSec + modMS resolution).
func modTimeEqualMS(a, b int64) bool {
	return a/1e6 == b/1e6
}

// suppress unused import warning if errors is referenced in future
var _ = errors.Is
var _ = fmt.Sprintf
