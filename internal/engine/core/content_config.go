package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func checkContentFolders(src model.Source, sources []model.Source) error {
	cp := src.ContentPolicy
	if !cp.Enabled {
		return nil
	}
	if len(cp.IncludePaths) == 0 && filepath.Dir(src.NativeRoot) == src.NativeRoot {
		return model.NewError(model.ErrContentNotConfigured, "select a content folder below the filesystem root")
	}
	for _, dir := range cp.IncludePaths {
		if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || !platform.PathUnderRoot(dir, src.NativeRoot, src.FilesystemIdentity.CaseSensitive) {
			return model.NewError(model.ErrInvalidQuery, "choose explicit content folders inside this source")
		}
	}
	return DetectContentProfileConflict(src, sources)
}

func activeSource(s model.Source) bool { return s.NamePolicy.Enabled || s.ContentPolicy.Enabled }

func (sr *sourceRuntime) setInactiveLocked() {
	sr.stopWorkLocked()
	sr.status.Counts = model.IndexCounts{}
	if sr.status.State != model.SourceStatePaused {
		sr.status.State = model.SourceStateReady
		sr.status.Stage = model.IndexStageReady
		sr.status.Reason = ""
		sr.status.ErrorCode = ""
		sr.status.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
	}
}

// Commit disk state before cancelling active extraction. An invalid folder,
// conflict or failed save leaves the existing scan, limits and revision intact.
func (e *Engine) applyContentLocked(p protocol.ContentConfigureParams) ([]model.Source, error) {
	sources := e.sourceSliceLocked()
	sort.Slice(sources, func(i, j int) bool { return sources[i].SourceID < sources[j].SourceID })
	updates, err := shared.PlanContentPolicies(sources, p.SourceID, p.ContentPolicy)
	if err != nil {
		return nil, err
	}
	limits := e.limits
	if p.ContentDiskBudgetBytes != nil {
		if *p.ContentDiskBudgetBytes <= 0 {
			return nil, model.NewError(model.ErrInvalidQuery, "content budget must be positive")
		}
		limits.ContentDiskBudgetBytes = *p.ContentDiskBudgetBytes
	}
	if p.MaxExtractWorkers != nil {
		if *p.MaxExtractWorkers < 1 || *p.MaxExtractWorkers > 2 {
			return nil, model.NewError(model.ErrInvalidQuery, "expected one or two workers")
		}
		limits.MaxExtractWorkers = *p.MaxExtractWorkers
	}
	globs := e.globalContentExcludeGlobs
	if p.GlobalContentExcludeGlobs != nil {
		globs = slices.Clone(p.GlobalContentExcludeGlobs)
	}
	rulesChanged := !slices.Equal(globs, e.globalContentExcludeGlobs)
	now := time.Now().UTC()
	var changed, previous []model.Source
	for i, src := range sources {
		sr := e.sources[src.SourceID]
		if cp, ok := updates[src.SourceID]; ok {
			src.ContentPolicy = sanitizeContentPolicy(cp, limits)
		} else if !src.ContentPolicy.Enabled || !(rulesChanged || sr.status.Coverage.BudgetExhausted && limits.ContentDiskBudgetBytes > e.limits.ContentDiskBudgetBytes) {
			continue
		}
		src.PolicyRevision = e.policyRevision + 1
		src.UpdatedAt = now
		sources[i] = src
		changed = append(changed, src)
		previous = append(previous, sr.source)
	}
	for _, s := range changed {
		if err := checkContentFolders(s, sources); err != nil {
			return nil, err
		}
	}
	oldLimits, oldGlobs := e.limits, e.globalContentExcludeGlobs
	e.policyRevision++
	e.limits.ContentDiskBudgetBytes = limits.ContentDiskBudgetBytes
	e.limits.MaxExtractWorkers = limits.MaxExtractWorkers
	e.globalContentExcludeGlobs = globs
	for _, src := range changed {
		e.sources[src.SourceID].source = src
	}
	if err := e.saveStateLocked(); err != nil {
		for _, src := range previous {
			e.sources[src.SourceID].source = src
		}
		e.policyRevision--
		e.limits.ContentDiskBudgetBytes = oldLimits.ContentDiskBudgetBytes
		e.limits.MaxExtractWorkers = oldLimits.MaxExtractWorkers
		e.globalContentExcludeGlobs = oldGlobs
		return nil, model.NewError(model.ErrInternal, fmt.Sprintf("persist content config: %v", err))
	}
	return changed, nil
}

func (e *Engine) ConfigureContent(p protocol.ContentConfigureParams) (protocol.ContentConfigureResult, error) {
	e.mu.Lock()
	changed, err := e.applyContentLocked(p)
	if err != nil {
		e.mu.Unlock()
		return protocol.ContentConfigureResult{}, err
	}
	result := protocol.ContentConfigureResult{PolicyRevision: e.policyRevision, ContentEpoch: e.contentEpoch}
	var scans []model.Source
	releaseBacking := false
	for _, src := range changed {
		sr := e.sources[src.SourceID]
		if result.Source == nil || src.SourceID == p.SourceID {
			result.Source = &src
		}
		sr.status.PolicyRevision = src.PolicyRevision
		sr.status.Coverage.BudgetExhausted = false
		if !activeSource(src) {
			sr.setInactiveLocked()
			releaseBacking = true
		} else if !src.NamePolicy.Enabled {
			sr.stopWorkLocked()
		} else if sr.cancelWork != nil {
			sr.cancelWork()
			sr.workContext, sr.cancelWork = nil, nil
		}
		e.dropQueuedTasksForSource(src.SourceID)
		if src.ContentPolicy.Enabled && sr.status.State != model.SourceStatePaused {
			scans = append(scans, src)
		}
	}
	anyContent := e.hasContentEnabledLocked()
	e.mu.Unlock()
	if len(changed) == 0 {
		return result, nil
	}
	pruned := e.recomputeContentPrune()
	e.snippetCache.Clear()
	if !anyContent {
		e.clearContentQueue()
		if e.extractor != nil {
			_ = e.extractor.Close()
		}
	}
	if releaseBacking {
		if err := e.compactNames(true); err != nil {
			return result, err
		}
	}
	if pruned {
		if err := e.publishSnapshot(); err != nil {
			return result, err
		}
	}
	if len(scans) > 0 {
		result.JobID = "job_" + uuid.NewString()[:8]
		jobID := result.JobID
		for _, src := range scans {
			e.inFlightScans.Add(1)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer e.inFlightScans.Add(-1)
				if !src.NamePolicy.Enabled {
					e.startWatcherForSource(src.SourceID)
				}
				e.scanAndReconcileSource(src.SourceID, src.Incarnation, jobID, src.NamePolicy.Enabled)
			}()
		}
	}
	for _, src := range changed {
		e.publishEvent(protocol.EventSourceChanged, src)
		for _, st := range e.IndexStatus(src.SourceID).Statuses {
			e.publishEvent(protocol.EventIndexStatus, st)
		}
	}
	return result, nil
}

func (e *Engine) hasContentEnabledLocked() bool {
	for _, s := range e.sources {
		if s.source.ContentPolicy.Enabled {
			return true
		}
	}
	return false
}
