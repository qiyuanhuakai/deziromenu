package core

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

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

	st := e.ntfsClient.Probe(e.ctx)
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
func (e *Engine) resolveEffectiveSourceMode(src model.Source) (effective model.SourceMode, fallbackReason string) {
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

	st := e.ntfsClient.Probe(e.ctx)
	if !st.Available {
		reason := st.Reason
		if reason == "" {
			reason = "NTFS privileged helper is unavailable or not elevated; using ordinary directory walk"
		}
		return model.SourceModeDirectoryWalk, reason
	}
	return model.SourceModeNTFSAccelerated, ""
}

// enumRootViaNTFSHelper streams caller-authorized metadata batches from the optional NTFS helper
// into discovered and returns the captured USN journal checkpoint.
func (e *Engine) enumRootViaNTFSHelper(
	ctx context.Context,
	src model.Source,
	allSources []model.Source,
	globalNameEx []string,
	discovered map[string]*IndexedEntry,
	counts *model.IndexCounts,
) (*ntfshelper.JournalCheckpoint, error) {
	if e.ntfsClient == nil {
		return nil, ntfshelper.ErrHelperUnavailable
	}

	var checkpoint *ntfshelper.JournalCheckpoint
	cs := src.FilesystemIdentity.CaseSensitive
	err := e.ntfsClient.EnumRoot(ctx, ntfshelper.EnumRootParams{
		RootPath:     src.NativeRoot,
		ExcludePaths: append(append([]string(nil), e.protectedPaths...), src.NamePolicy.ExcludePaths...),
		BatchSize:    ntfshelper.MaxBatchRecords,
	}, func(batch ntfshelper.EnumRootBatch) error {
		if counts != nil {
			counts.Inaccessible += int64(batch.SkippedInaccessible)
		}
		for _, rec := range batch.Records {
			if counts != nil {
				counts.Scanned++
			}
			memberships := EffectiveNameMembership(rec.NativePath, allSources, globalNameEx, e.protectedPaths)
			if len(memberships) == 0 {
				if counts != nil {
					counts.Excluded++
				}
				continue
			}
			ent := metadataRecordToIndexedEntry(rec, src, memberships, cs)
			discovered[ent.FileRef.OpaqueEntryID] = ent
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
				e.entryByPathKey[platform.CanonicalComparePath(ent.FileRef.CurrentNativePath, cs)] = ent.FileRef.OpaqueEntryID
				changed = true
			}
		default:
			memberships := EffectiveNameMembership(rec.NativePath, allSources, globalNameEx, e.protectedPaths)
			if len(memberships) > 0 {
				ent := metadataRecordToIndexedEntry(rec, src, memberships, cs)
				e.entries[ent.FileRef.OpaqueEntryID] = ent
				e.entryByPathKey[platform.CanonicalComparePath(ent.FileRef.CurrentNativePath, cs)] = ent.FileRef.OpaqueEntryID
				changed = true
			}
		}
	}
	cur.status.Counts.Indexed = e.countEntriesForSourceLocked(sourceID)
	e.mu.Unlock()

	if changed {
		e.nameQueryCache.Clear()
		_ = e.publishSnapshot()
	}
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
