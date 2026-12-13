package core

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const defaultNTFSProbeTTL = 2 * time.Second

// probeNTFSHelper probes the optional Windows NTFS privileged metadata helper live (with a short
// throttled cache when force == false) and automatically upgrades eligible configured sources
// onto NTFS acceleration as soon as the helper comes online (v0.1.3).
// Must NEVER be called while holding e.mu!
func (e *Engine) probeNTFSHelper(ctx context.Context, force bool) ntfshelper.HelperStatus {
	if e.ntfsClient == nil {
		return ntfshelper.HelperStatus{
			Installed:       ntfshelper.IsHelperBinaryInstalled(),
			Running:         false,
			Available:       false,
			Elevated:        false,
			ProtocolVersion: ntfshelper.HelperProtocolVersion,
			Reason:          "NTFS helper disabled; using ordinary directory walk mode",
		}
	}

	ttl := e.ntfsProbeTTL
	if ttl <= 0 {
		ttl = defaultNTFSProbeTTL
	}
	if !force {
		e.ntfsProbeMu.Lock()
		if e.ntfsHasProbe && time.Since(e.ntfsProbeAt) < ttl {
			cached := e.ntfsLastState
			e.ntfsProbeMu.Unlock()
			return cached
		}
		e.ntfsProbeMu.Unlock()
	}

	if ctx == nil {
		ctx = e.ctx
	}
	st := e.ntfsClient.Probe(ctx)

	e.ntfsProbeMu.Lock()
	prevRunning := e.ntfsLastState.Running
	prevAvail := e.ntfsLastState.Available
	e.ntfsLastState = st
	e.ntfsProbeAt = time.Now()
	e.ntfsHasProbe = true
	e.ntfsProbeMu.Unlock()

	if st.Available {
		upgraded := e.autoUpgradeEligibleSourcesToNTFS()
		// If helper just came online (Running/Available false -> true) and no source needed upgrading,
		// still broadcast EventIndexStatus so subscribed UI clients immediately refresh NTFSHelper status!
		if upgraded == 0 && (!prevRunning || !prevAvail) {
			e.mu.RLock()
			statuses := e.statusesLocked("")
			e.mu.RUnlock()
			for _, status := range statuses {
				e.publishEvent(protocol.EventIndexStatus, status)
			}
		}
	} else if prevRunning && !st.Running {
		// Helper went offline: notify subscribed clients so UI status reflects live helper state.
		e.mu.RLock()
		statuses := e.statusesLocked("")
		e.mu.RUnlock()
		for _, status := range statuses {
			e.publishEvent(protocol.EventIndexStatus, status)
		}
	}
	return st
}

// autoUpgradeEligibleSourcesToNTFS switches any non-paused local NTFS source whose requested mode
// is auto or ntfs_accelerated from ordinary directory_walk fallback onto live NTFS acceleration
// as soon as the privileged helper becomes available, triggering a fresh NTFS scan/checkpoint.
func (e *Engine) autoUpgradeEligibleSourcesToNTFS() int {
	if e.closed.Load() || e.ctx.Err() != nil {
		return 0
	}

	type upgradeTarget struct {
		id     string
		inc    uint64
		src    model.Source
		status model.IndexStatus
	}
	var targets []upgradeTarget

	e.mu.Lock()
	for id, sr := range e.sources {
		if sr.status.State == model.SourceStatePaused || sr.status.State == model.SourceStateCorrupt {
			continue
		}
		if sr.source.Mode != model.SourceModeNTFSAccelerated && sr.source.Mode != model.SourceModeAuto {
			continue
		}
		if sr.status.Mode == model.SourceModeNTFSAccelerated {
			continue
		}
		if sr.source.FilesystemIdentity.Network {
			continue
		}
		if sr.source.FilesystemIdentity.FSType != "" && !strings.EqualFold(sr.source.FilesystemIdentity.FSType, "NTFS") {
			continue
		}
		if !sr.ntfsFallbackAt.IsZero() && time.Since(sr.ntfsFallbackAt) < 30*time.Second {
			continue
		}
		sr.status.Mode = model.SourceModeNTFSAccelerated
		sr.status.RequestedMode = sr.source.Mode
		sr.status.FallbackReason = ""
		sr.status.State = model.SourceStateCatchingUp
		sr.status.Reason = "NTFS privileged helper online; switching to NTFS acceleration"
		sr.ntfsCheckpoint = nil
		// Immediately preempt any in-flight ordinary walk on this source so NTFS upgrade starts cleanly!
		if sr.scanCancel != nil {
			sr.scanCancel()
		}
		targets = append(targets, upgradeTarget{
			id:     id,
			inc:    sr.source.Incarnation,
			src:    sr.source,
			status: sr.status,
		})
	}
	e.mu.Unlock()

	for _, t := range targets {
		t := t
		e.publishEvent(protocol.EventIndexStatus, t.status)
		e.publishEvent(protocol.EventSourceChanged, t.src)
		jobID := "ntfs_upgrade_" + uuid.NewString()[:8]
		e.inFlightScans.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.inFlightScans.Add(-1)
			e.scanAndReconcileSource(t.id, t.inc, jobID, false)
		}()
	}
	return len(targets)
}

// probeNTFSHelperInfo probes the optional Windows NTFS privileged metadata helper without blocking
// and returns a structured NTFSHelperInfo for EngineCapabilities & DiagnosticsSummary (Spec IDX-005).
func (e *Engine) probeNTFSHelperInfo() *model.NTFSHelperInfo {
	if e.ntfsClient == nil {
		return &model.NTFSHelperInfo{
			Installed:       ntfshelper.IsHelperBinaryInstalled(),
			Running:         false,
			Available:       false,
			Elevated:        false,
			PipeAddress:     ntfshelper.DefaultPipeName,
			ProtocolVersion: ntfshelper.HelperProtocolVersion,
			ActiveMode:      model.SourceModeDirectoryWalk,
			FallbackReason:  "NTFS helper disabled; using ordinary directory walk mode",
			ModeSummary:     "普通目录扫描模式（未启用 NTFS 特权加速）",
		}
	}

	st := e.probeNTFSHelper(e.ctx, false)
	activeMode := model.SourceModeDirectoryWalk
	modeSummary := "普通目录扫描模式（跨平台一致，首次扫描耗时高于 NTFS MFT 加速）"
	if st.Available {
		activeMode = model.SourceModeNTFSAccelerated
		modeSummary = "NTFS 特权元数据加速可用（可选用于本地 NTFS 卷，正文与索引仍归普通用户引擎所有）"
	}
	return &model.NTFSHelperInfo{
		Installed:       st.Installed,
		Running:         st.Running,
		Available:       st.Available,
		Elevated:        st.Elevated,
		PipeAddress:     ntfshelper.DefaultPipeName,
		HelperVersion:   st.AppVersion,
		ProtocolVersion: st.ProtocolVersion,
		ActiveMode:      activeMode,
		FallbackReason:  st.Reason,
		ModeSummary:     modeSummary,
	}
}

// resolveEffectiveSourceMode determines whether a source can use NTFS acceleration right now
// or must gracefully fall back to ordinary directory walk mode (Spec IDX-005).
// Must NEVER be called while holding e.mu!
func (e *Engine) resolveEffectiveSourceMode(src model.Source) (effective model.SourceMode, fallbackReason string) {
	return e.resolveEffectiveSourceModeLive(e.ctx, src, true)
}

func (e *Engine) resolveEffectiveSourceModeLive(ctx context.Context, src model.Source, forceProbe bool) (effective model.SourceMode, fallbackReason string) {
	req := src.Mode
	if req == "" || req == model.SourceModeDirectoryWalk {
		return model.SourceModeDirectoryWalk, ""
	}
	if runtime.GOOS != "windows" && e.ntfsClient == nil {
		return model.SourceModeDirectoryWalk, "NTFS acceleration is Windows-only; using ordinary directory walk"
	}
	if e.ntfsClient == nil {
		return model.SourceModeDirectoryWalk, "NTFS privileged helper not configured; using ordinary directory walk"
	}
	if src.FilesystemIdentity.Network {
		return model.SourceModeDirectoryWalk, "network filesystem does not support NTFS MFT/USN acceleration; using ordinary directory walk"
	}
	if src.FilesystemIdentity.FSType != "" && !strings.EqualFold(src.FilesystemIdentity.FSType, "NTFS") {
		return model.SourceModeDirectoryWalk, fmt.Sprintf("filesystem %q is not NTFS; using ordinary directory walk", src.FilesystemIdentity.FSType)
	}

	st := e.probeNTFSHelper(ctx, forceProbe)
	if !st.Available {
		reason := st.Reason
		if reason == "" {
			reason = "NTFS privileged helper is unavailable or not elevated; using ordinary directory walk"
		}
		return model.SourceModeDirectoryWalk, reason
	}
	return model.SourceModeNTFSAccelerated, ""
}

// enumRootViaNTFSHelperCompact streams caller-authorized MFT metadata batches directly into a
// pointer-free CompactWalkBuilder (zero giant map[string]*IndexedEntry heap allocation!) and
// fires onProgress continuously for live UI scan progress reporting (v0.1.4).
func (e *Engine) enumRootViaNTFSHelperCompact(
	ctx context.Context,
	src model.Source,
	allSources []model.Source,
	globalNameEx []string,
	sourceBit map[string]uint32,
	out *CompactWalkBuilder,
	counts *model.IndexCounts,
	onProgress func(),
) (*ntfshelper.JournalCheckpoint, error) {
	if e.ntfsClient == nil {
		return nil, ntfshelper.ErrHelperUnavailable
	}

	var checkpoint *ntfshelper.JournalCheckpoint
	cs := src.FilesystemIdentity.CaseSensitive
	singleSource := len(allSources) == 1 && allSources[0].SourceID == src.SourceID
	selfBit := sourceBit[src.SourceID]
	if selfBit == 0 {
		selfBit = 1
	}

	err := e.ntfsClient.EnumRoot(ctx, ntfshelper.EnumRootParams{
		RootPath:     src.NativeRoot,
		ExcludePaths: append(append([]string(nil), e.protectedPaths...), src.NamePolicy.ExcludePaths...),
		BatchSize:    ntfshelper.MaxBatchRecords,
	}, func(batch ntfshelper.EnumRootBatch) error {
		if counts != nil {
			counts.Inaccessible += int64(batch.SkippedInaccessible)
			if batch.ProgressScanned > counts.Scanned {
				counts.Scanned = batch.ProgressScanned
			}
		}
		if len(batch.Records) == 0 {
			if onProgress != nil {
				onProgress()
			}
			if batch.Checkpoint != nil {
				cpCopy := *batch.Checkpoint
				checkpoint = &cpCopy
			}
			return nil
		}
		for _, rec := range batch.Records {
			if counts != nil {
				if counts.Scanned < batch.ProgressScanned {
					counts.Scanned = batch.ProgressScanned
				} else {
					counts.Scanned++
				}
			}
			var mask uint32
			if singleSource {
				if !src.NamePolicy.Enabled ||
					platform.IsVirtualOrExcludedMount(rec.NativePath) ||
					matchesAnyExclude(rec.NativePath, src.NativeRoot, src.NamePolicy.ExcludePaths, src.NamePolicy.ExcludeGlobs, cs) ||
					matchesAnyGlob(rec.NativePath, src.NativeRoot, globalNameEx, cs) {
					if counts != nil {
						counts.Excluded++
					}
					continue
				}
				excludedProt := false
				for _, prot := range e.protectedPaths {
					if prot != "" && platform.PathUnderRoot(rec.NativePath, prot, platform.DefaultCaseSensitive()) {
						excludedProt = true
						break
					}
				}
				if excludedProt {
					if counts != nil {
						counts.Excluded++
					}
					continue
				}
				mask = selfBit
			} else {
				memberships := EffectiveNameMembership(rec.NativePath, allSources, globalNameEx, e.protectedPaths)
				if len(memberships) == 0 {
					if counts != nil {
						counts.Excluded++
					}
					continue
				}
				for _, sid := range memberships {
					mask |= sourceBit[sid]
				}
			}

			name := rec.Name
			if name == "" {
				name = filepath.Base(rec.NativePath)
			}
			parent := filepath.Dir(rec.NativePath)
			isDir := rec.IsDir && !rec.IsReparse
			cls := query.ClassifyFile(name, isDir)
			out.Add(
				parent,
				name,
				rec.FRN,
				rec.SizeBytes,
				rec.ModTimeUnixNano,
				cls.TypeGroup,
				cls.CompoundExt,
				mask,
				isDir,
				rec.IsReparse,
				rec.IsOffline,
				rec.SizeKnown && !isDir,
				rec.FRN != 0,
				cs,
			)
			if onProgress != nil && counts != nil && counts.Scanned&255 == 0 {
				onProgress()
			}
		}
		if onProgress != nil {
			onProgress()
		}
		if batch.Checkpoint != nil {
			cpCopy := *batch.Checkpoint
			checkpoint = &cpCopy
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return checkpoint, nil
}

// PollNTFSJournal replays incremental USN deltas from the NTFS helper for sourceID,
// handling journal gap/reset resync signals, volume disconnect, cross-dir renames, and ACL revocation (Spec IDX-005).
func (e *Engine) PollNTFSJournal(ctx context.Context, sourceID string) error {
	if e.ntfsClient == nil {
		return ntfshelper.ErrHelperUnavailable
	}

	e.mu.RLock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.ntfsCheckpoint == nil || sr.status.Mode != model.SourceModeNTFSAccelerated {
		e.mu.RUnlock()
		return nil
	}
	src := sr.source
	inc := sr.source.Incarnation
	cp := *sr.ntfsCheckpoint
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	e.mu.RUnlock()

	res, err := e.ntfsClient.ReadJournal(ctx, ntfshelper.ReadJournalParams{
		RootPath:   src.NativeRoot,
		JournalID:  cp.JournalID,
		StartUSN:   cp.NextUSN,
		MaxRecords: ntfshelper.MaxBatchRecords,
	})
	if err != nil {
		// Helper disconnected or denied: fall back gracefully to directory walk + watcher (Spec IDX-005).
		e.mu.Lock()
		if cur, ok := e.sources[sourceID]; ok && cur.source.Incarnation == inc {
			cur.status.Mode = model.SourceModeDirectoryWalk
			cur.status.FallbackReason = fmt.Sprintf("NTFS journal read failed (%v); fell back to directory walk", err)
			cur.ntfsCheckpoint = nil
			e.publishEvent(protocol.EventIndexStatus, cur.status)
		}
		e.mu.Unlock()
		e.startWatcherForSource(sourceID)
		return err
	}

	if res.VolumeDisconnected {
		e.mu.Lock()
		if cur, ok := e.sources[sourceID]; ok && cur.source.Incarnation == inc {
			cur.status.State = model.SourceStateOffline
			cur.status.ErrorCode = model.ErrSourceOffline
			cur.status.Reason = "NTFS volume disconnected"
			e.publishEvent(protocol.EventIndexStatus, cur.status)
		}
		e.mu.Unlock()
		return nil
	}

	if res.ResyncRequired {
		e.mu.Lock()
		if cur, ok := e.sources[sourceID]; ok && cur.source.Incarnation == inc {
			cur.status.State = model.SourceStateCatchingUp
			cur.status.Reason = res.ResyncReason
			cpNew := res.Checkpoint
			cur.ntfsCheckpoint = &cpNew
			e.publishEvent(protocol.EventIndexStatus, cur.status)
		}
		e.mu.Unlock()
		e.inFlightScans.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.inFlightScans.Add(-1)
			e.scanAndReconcileSource(sourceID, inc, "ntfs_resync_"+sourceID, false)
		}()
		return nil
	}

	// Apply incremental metadata deltas under lock.
	changed := false
	cs := src.FilesystemIdentity.CaseSensitive
	e.mu.Lock()
	cur, ok := e.sources[sourceID]
	if !ok || cur.source.Incarnation != inc {
		e.mu.Unlock()
		return nil
	}
	cpNew := res.Checkpoint
	cur.ntfsCheckpoint = &cpNew

	if len(res.Records) > 0 {
		e.ensureWorkingEntriesLocked()
		e.entriesDirtySeq++
	}
	for _, rec := range res.Records {
		switch rec.ChangeKind {
		case ntfshelper.ChangeDeleted, ntfshelper.ChangeACLRevoked:
			oldID := platform.ComputeOpaqueEntryID(defaultDomainID, []byte(rec.NativePath), cs)
			if _, exists := e.entries[oldID]; exists {
				e.removeEntryLocked(oldID)
				changed = true
			}
		case ntfshelper.ChangeRenamed:
			if rec.OldNativePath != "" {
				oldID := platform.ComputeOpaqueEntryID(defaultDomainID, []byte(rec.OldNativePath), cs)
				if _, exists := e.entries[oldID]; exists {
					e.removeEntryLocked(oldID)
					changed = true
				}
			}
			memberships := EffectiveNameMembership(rec.NativePath, allSources, globalNameEx, e.protectedPaths)
			if len(memberships) > 0 {
				ent := metadataRecordToIndexedEntry(rec, src, memberships, cs)
				e.entries[ent.FileRef.OpaqueEntryID] = ent
				changed = true
			}
		default:
			memberships := EffectiveNameMembership(rec.NativePath, allSources, globalNameEx, e.protectedPaths)
			if len(memberships) > 0 {
				ent := metadataRecordToIndexedEntry(rec, src, memberships, cs)
				e.entries[ent.FileRef.OpaqueEntryID] = ent
				changed = true
			}
		}
	}
	cur.status.Counts.Indexed = e.countEntriesForSourceLocked(sourceID)
	cur.status.Mode = model.SourceModeNTFSAccelerated
	if cur.status.State != model.SourceStatePaused {
		cur.status.State = model.SourceStateReady
		cur.status.Stage = model.IndexStageReady
		cur.status.Reason = ""
	}
	now := time.Now().UTC()
	cur.lastReadyUnix = now.Unix()
	cur.status.LastSyncTime = &now
	cur.status.CheckpointTime = &now
	if cpNew.NextUSN != cp.NextUSN || cpNew.JournalID != cp.JournalID || changed {
		_ = e.saveStateLocked()
	}
	stSnap := cur.status
	e.mu.Unlock()

	if changed {
		e.nameQueryCache.Clear()
		_ = e.publishSnapshot()
	}
	e.publishEvent(protocol.EventIndexStatus, stSnap)
	return nil
}

func metadataRecordToIndexedEntry(rec ntfshelper.MetadataRecord, src model.Source, memberships []string, cs bool) *IndexedEntry {
	rawBytes := []byte(rec.NativePath)
	opaqueEntryID := platform.ComputeOpaqueEntryID(defaultDomainID, rawBytes, cs)
	fid := platform.FileIdentity{
		VolumeID:       src.FilesystemIdentity.VolumeID,
		ObjectID:       rec.FRN,
		IdentityStable: rec.FRN != 0,
	}
	opaqueObjID := platform.ComputeOpaqueObjectID(defaultDomainID, fid, rawBytes, cs)
	name := rec.Name
	if name == "" {
		name = filepath.Base(rec.NativePath)
	}
	parent := filepath.Dir(rec.NativePath)
	isDir := rec.IsDir && !rec.IsReparse
	cls := query.ClassifyFile(name, isDir)

	return &IndexedEntry{
		ObjectID: rec.FRN,
		FileRef: model.FileRef{
			IndexDomainID:          defaultDomainID,
			OpaqueObjectID:         opaqueObjID,
			OpaqueEntryID:          opaqueEntryID,
			IdentityStable:         rec.FRN != 0,
			SourceMemberships:      memberships,
			CurrentNativePath:      rec.NativePath,
			CurrentNativePathBytes: rawBytes,
			FileVersion: model.FileVersion{
				SizeBytes:          rec.SizeBytes,
				SizeKnown:          rec.SizeKnown && !isDir,
				ModTimeUnixNano:    rec.ModTimeUnixNano,
				ChangeTimeUnixNano: rec.ChangeTimeUnixNano,
			},
			IsDir:     isDir,
			IsSymlink: rec.IsReparse,
			IsOffline: rec.IsOffline,
		},
		Name:          name,
		NameFold:      FoldMatchKey(name),
		ParentPath:    parent,
		PathFold:      FoldMatchKey(rec.NativePath),
		TypeGroup:     cls.TypeGroup,
		Extension:     cls.CompoundExt,
		CaseSensitive: cs,
	}
}
