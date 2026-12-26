package appcore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	defaultAppsTopNInAll = 5
	defaultPageSize      = 50
	contentFirstPage     = 12
	maxUIResultCap       = 500
)

var scopeCycleOrder = []model.SearchScope{
	model.ScopeAll,
	model.ScopeApps,
	model.ScopeFiles,
	model.ScopeContent,
}

func (c *Core) setScopeLocked(scope model.SearchScope) {
	switch scope {
	case model.ScopeAll, model.ScopeApps, model.ScopeFiles, model.ScopeContent:
	default:
		return
	}
	if c.vm.Scope == scope {
		return
	}
	// Spec §3.1 + v0.1.3: Preserve RawQuery on scope switch while clearing strictly incompatible filter chips
	// so the filter bar stays conflict-free (no file chips on Apps, no folders/media on Content).
	if scope == model.ScopeApps || scope == model.ScopeAll {
		c.setDirectoryLocked("")
	}
	c.vm.Scope = scope
	if !c.vm.Sort.ValidFor(scope) {
		c.vm.Sort = model.SortRelevance
	}
	c.vm.ScopeSubtitle = c.scopeSubtitleLocked(scope)
	c.vm.FilterChips = sanitizeFilterChips(c.vm.FilterChips, c.vm.FilterChips, scope)
	c.userMovedSelect = false
	c.refreshEmptyStateLocked()
	c.recomputeQueryLocked()
}

// sanitizeFilterChips enforces conflict-free filter combinations across scopes (v0.1.3):
//   - ScopeApps: clears all file-only chips
//   - ScopeContent: removes kind:folder and non-text media types (image/audio/video/archive)
//   - kind:file vs kind:folder: mutually exclusive; kind:folder clears Types/Extensions/Sizes,
//     and adding Types/Extensions/Sizes clears kind:folder
//   - Modified time presets: mutually exclusive single-select
func sanitizeFilterChips(prev, next model.QueryFilters, scope model.SearchScope) model.QueryFilters {
	if scope == model.ScopeApps {
		return model.QueryFilters{}
	}

	out := model.QueryFilters{
		Types:      append([]model.TypeGroup(nil), next.Types...),
		Extensions: append([]string(nil), next.Extensions...),
		Kinds:      append([]model.EntryKindFilter(nil), next.Kinds...),
		InPaths:    append([]string(nil), next.InPaths...),
		Sizes:      append([]model.SizeFilter(nil), next.Sizes...),
		Modified:   append([]model.TimeRangeFilter(nil), next.Modified...),
	}

	// 1. Mutually exclusive kind:file vs kind:folder.
	if len(out.Kinds) > 1 {
		// Keep whichever kind was newly added compared to prev; otherwise keep last.
		kept := out.Kinds[len(out.Kinds)-1]
		for _, k := range out.Kinds {
			if !containsKind(prev.Kinds, k) {
				kept = k
				break
			}
		}
		out.Kinds = []model.EntryKindFilter{kept}
	}

	// 2. ScopeContent: strip kind:folder and non-content media type groups.
	if scope == model.ScopeContent {
		var validKinds []model.EntryKindFilter
		for _, k := range out.Kinds {
			if k != model.EntryKindFolder {
				validKinds = append(validKinds, k)
			}
		}
		out.Kinds = validKinds

		var validTypes []model.TypeGroup
		for _, tg := range out.Types {
			switch tg {
			case model.TypeGroupImage, model.TypeGroupAudio, model.TypeGroupVideo, model.TypeGroupArchive, model.TypeGroupFolder, model.TypeGroupApp:
				continue
			default:
				validTypes = append(validTypes, tg)
			}
		}
		out.Types = validTypes
	}

	// 3. Conflict resolution between kind:folder and file-only dimensions (Types / Extensions / Sizes).
	hasFolderKind := containsKind(out.Kinds, model.EntryKindFolder)
	hadFolderKind := containsKind(prev.Kinds, model.EntryKindFolder)
	hasFileAttrs := len(out.Types) > 0 || len(out.Extensions) > 0 || len(out.Sizes) > 0
	if hasFolderKind && hasFileAttrs {
		if !hadFolderKind {
			// User just picked kind:folder -> clear conflicting file-only chips.
			out.Types = nil
			out.Extensions = nil
			out.Sizes = nil
		} else {
			// User just picked a file type/ext/size -> clear kind:folder.
			out.Kinds = nil
		}
	}

	// 4. Time presets are mutually exclusive single-select (keep latest selected).
	if len(out.Modified) > 1 {
		out.Modified = []model.TimeRangeFilter{out.Modified[len(out.Modified)-1]}
	}

	return out
}

func containsKind(list []model.EntryKindFilter, target model.EntryKindFilter) bool {
	for _, k := range list {
		if k == target {
			return true
		}
	}
	return false
}

func (c *Core) cycleScopeLocked(delta int) {
	if delta == 0 {
		delta = 1
	}
	idx := 0
	for i, sc := range scopeCycleOrder {
		if sc == c.vm.Scope {
			idx = i
			break
		}
	}
	n := len(scopeCycleOrder)
	next := (idx + delta) % n
	if next < 0 {
		next += n
	}
	c.setScopeLocked(scopeCycleOrder[next])
}

func (c *Core) clearIncompatibleFiltersLocked() {
	c.vm.RawQuery = query.WithoutIncompatible(c.vm.RawQuery, c.vm.Scope)
	c.userMovedSelect = false
	switch c.vm.Scope {
	case model.ScopeApps:
		c.vm.FilterChips = model.QueryFilters{}
	case model.ScopeContent:
		var kept []model.EntryKindFilter
		for _, k := range c.vm.FilterChips.Kinds {
			if k != model.EntryKindFolder {
				kept = append(kept, k)
			}
		}
		c.vm.FilterChips.Kinds = kept
	}
	c.recomputeQueryLocked()
}

func (c *Core) cancelInFlightSearchLocked() {
	if c.searchTimer != nil {
		c.searchTimer.Stop()
		c.searchTimer = nil
	}
	if c.searchCancel != nil {
		c.searchCancel()
		c.searchCancel = nil
	}
	reqID, engine := c.activeRequestID, c.engine
	c.activeRequestID = ""
	if reqID != "" && engine != nil && c.vm.BackendConnected {
		qSeq := c.querySeq
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_ = engine.Cancel(ctx, protocol.CancelParams{
				RequestID:     reqID,
				QuerySequence: qSeq,
			})
		}()
	}
	c.vm.LoadingApps = false
	c.vm.LoadingFiles = false
	c.vm.LoadingContent = false
	c.vm.SearchInProgress = false
	c.loadingMoreCursor = ""
}

// recomputeQueryLocked parses the query, updates query_sequence, cancels previous tasks,
// executes immediate local app matching (0ms), and schedules debounced file/content RPCs (Spec QRY-001..005).
func (c *Core) recomputeQueryLocked() {
	c.recomputeQueryAfterLocked(0)
}

func (c *Core) recomputeQueryAfterLocked(minDelay time.Duration) {
	// A backend event must not restart a suspended search behind Favorites.
	c.suspendedResults = 0
	if c.vm.RawQuery != "" && c.iconWarmCancel != nil {
		c.iconWarmCancel()
		c.iconWarmCancel = nil
	}
	if c.vm.ActiveView == ViewLibrary {
		return
	}
	c.clearFileSelectionLocked()
	c.cancelCommandLocked()
	c.cancelInFlightSearchLocked()
	c.querySeq++
	c.vm.QuerySequence = c.querySeq
	c.searchStartedAt = c.opts.Now()
	c.vm.SearchElapsedMs = 0
	c.nextCursor = ""
	c.loadingMoreCursor = ""
	c.vm.HasMore = false
	c.vm.ResultError = nil
	c.vm.Coverage = model.Coverage{}
	c.vm.ResultCount = model.ResultCount{}
	c.rawFileResults = nil
	c.vm.FileResults = nil
	c.vm.ContentResults = nil
	c.vm.AppResults = nil
	c.vm.AppResultsTotal = 0
	c.vm.FlatResults = nil
	c.vm.ShowingModified = false
	if c.recentCancel != nil && strings.TrimSpace(c.vm.RawQuery) != "" {
		c.resetRecentsLocked()
	}
	if !c.userMovedSelect {
		c.vm.SelectedResultID = ""
	}
	c.vm.EffectiveFilters = model.QueryFilters{}
	c.vm.ParsedQuery = model.QueryAST{}
	c.vm.ScopeIncompatible = nil

	queryText, handled := c.searchCommandsLocked()
	if handled {
		return
	}
	parsed, parseErr := query.ParseWithOptions(queryText, query.ParseOptions{
		Now: c.opts.Now(),
	})
	if parseErr != nil {
		if appErr, ok := parseErr.(*model.AppError); ok {
			c.vm.QueryError = appErr
		} else {
			c.vm.QueryError = model.NewError(model.ErrInvalidQuery, parseErr.Error())
		}
		c.vm.ParsedQuery = parsed
		c.vm.IsEmptyInput = false
		c.vm.FlatResults = nil
		c.vm.SelectedResultID = ""
		return
	}
	c.vm.QueryError = nil

	chips, err := query.ResolveDates(c.vm.FilterChips, c.opts.Now())
	if err != nil {
		c.vm.QueryError = model.NewError(model.ErrInvalidQuery, "invalid date filter")
		c.vm.IsEmptyInput = false
		c.vm.SelectedResultID = ""
		return
	}
	merged := query.MergeFilters(parsed, chips)
	wasEmpty := merged.IsEmpty()
	if !c.constrainDirectoryLocked(&merged) {
		return
	}
	incompatible := query.CheckScopeCompatibility(merged, c.vm.Scope)
	merged.ScopeIncompatible = incompatible
	c.vm.ParsedQuery = merged
	c.vm.EffectiveFilters = merged.Filters
	c.vm.ScopeIncompatible = incompatible

	if c.vm.Directory != "" && wasEmpty || c.vm.Scope == model.ScopeContent && !merged.HasText() && !merged.Filters.IsEmpty() {
		c.vm.IsEmptyInput = false
		c.vm.SelectedResultID = ""
		return
	}
	// Empty input guard (Spec §3.1): NEVER send empty full-DB enumeration to file/content backend!
	if strings.TrimSpace(c.vm.RawQuery) == "" && merged.Filters.IsEmpty() {
		c.vm.IsEmptyInput = true
		c.vm.FlatResults = nil
		c.vm.SelectedResultID = ""
		c.refreshEmptyStateLocked()
		c.loadRecentFilesLocked()
		return
	}
	c.vm.IsEmptyInput = false

	// 1. Immediate (0ms) local app catalog search for ScopeAll & ScopeApps (never blocked by slow engine!).
	if c.vm.Scope == model.ScopeAll || c.vm.Scope == model.ScopeApps {
		c.runLocalAppSearchLocked()
		if c.vm.Scope == model.ScopeAll && merged.Filters.IsEmpty() && queryText == c.vm.RawQuery && len([]rune(strings.TrimSpace(queryText))) >= 2 {
			c.vm.CommandResults = commandItems(c.uiCommandMatches(queryText, 3))
		}
		c.rebuildFlatResultsLocked()
	}

	if c.vm.Scope == model.ScopeApps {
		c.vm.SearchInProgress = false
		c.vm.SearchElapsedMs = max(int64(1), c.opts.Now().Sub(c.searchStartedAt).Milliseconds())
		c.vm.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
		total := int64(c.vm.AppResultsTotal)
		c.vm.ResultCount = model.ResultCount{Matched: &total, Shown: len(c.vm.FlatResults), Kind: model.CountExact}
		return
	}

	// 2. Content scope unconfigured check (Spec TXT-001): show explicit setup state instead of fake zero-match!
	if c.vm.Scope == model.ScopeContent && !c.vm.ContentConfigured && len(c.vm.Sources) > 0 {
		c.vm.Coverage = model.Coverage{
			Complete: false,
			State:    model.CoverageUnconfigured,
			Hint:     i18n.T(c.vm.ActiveLocale, "search.content.unconfigured.desc"),
		}
		c.vm.ResultError = model.NewError(model.ErrContentNotConfigured, i18n.T(c.vm.ActiveLocale, "search.content.unconfigured.title"))
		c.rebuildFlatResultsLocked()
		return
	}

	// 3. Backend availability check: app results in ScopeAll remain usable even if file engine is down (Spec §13.4).
	if c.engine == nil || !c.vm.BackendConnected {
		c.vm.ResultError = model.NewError(model.ErrBackendUnavailable, i18n.T(c.vm.ActiveLocale, "error.backend_unavailable"))
		c.vm.Coverage = model.Coverage{
			Complete: false,
			State:    model.CoveragePartialSourceError,
			Hint:     i18n.T(c.vm.ActiveLocale, "error.backend_unavailable"),
		}
		c.rebuildFlatResultsLocked()
		return
	}

	// 4. Schedule debounced engine search (80ms files, 150ms content per Spec QRY-005).
	var debounce time.Duration
	var targetScope model.SearchScope
	if c.vm.Scope == model.ScopeContent {
		targetScope = model.ScopeContent
		debounce = c.contentDebounce()
		c.vm.LoadingContent = true
		c.vm.SearchInProgress = true
	} else {
		targetScope = model.ScopeFiles
		debounce = c.fileDebounce()
		c.vm.LoadingFiles = true
		c.vm.SearchInProgress = true
	}

	debounce = max(debounce, minDelay)
	qSeq := c.querySeq
	astCopy := merged
	rawQuery := queryText
	sortOrder := c.vm.Sort
	incPath := c.vm.IncludePathMatch
	enableFuzzy := c.vm.EnableFuzzy

	if debounce <= 0 {
		c.dispatchEngineSearchLocked(qSeq, targetScope, rawQuery, astCopy, sortOrder, "", incPath, enableFuzzy, false)
		return
	}

	c.searchTimer = time.AfterFunc(debounce, func() {
		// Re-enter single-writer loop via action or directly spawn? Better: dispatch safely through event loop!
		c.emitInternal(internalEvent{
			kind:       evSearchBatch,
			querySeq:   qSeq,
			requestID:  "__debounce_fire__",
			scope:      targetScope,
			isLoadMore: false,
		})
	})
}

func (c *Core) runLocalAppSearchLocked() {
	// Applications do not participate in file-only filters. This also
	// applies to asynchronous application refreshes during a search.
	if c.vm.QueryError != nil || c.vm.Scope == model.ScopeAll && !c.vm.ParsedQuery.Filters.IsEmpty() {
		c.vm.AppResults = nil
		c.vm.AppResultsTotal = 0
		return
	}
	histSnap := c.history.Snapshot(c.catalog.HiddenAppIDs())
	allApps := c.catalog.SearchApps(c.vm.ParsedQuery, histSnap.RankingStats, c.vm.Sort)
	c.vm.AppResultsTotal = len(allApps)
	c.vm.AppResults = allApps
}

func (c *Core) dispatchEngineSearchLocked(
	qSeq uint64,
	scope model.SearchScope,
	rawQuery string,
	ast model.QueryAST,
	sortOrder model.SortOrder,
	cursor string,
	includePathMatch bool,
	enableFuzzy bool,
	isLoadMore bool,
) {
	if c.engine == nil || !c.vm.BackendConnected || c.vm.CommandMode {
		return
	}
	c.requestSeq++
	reqID := fmt.Sprintf("q-%d-%d", qSeq, c.requestSeq)
	c.activeRequestID = reqID
	instanceID := c.backendInstanceID

	limits := model.DefaultResourceLimits()
	if c.vm.Capabilities.Engine != nil {
		limits = c.vm.Capabilities.Engine.ResourceLimits
	}
	reqDeadline := limits.FileQueryDeadlineMS
	if scope == model.ScopeContent {
		reqDeadline = limits.ContentQueryDeadlineMS
	}
	if reqDeadline <= 0 {
		if scope == model.ScopeContent {
			reqDeadline = model.DefaultResourceLimits().ContentQueryDeadlineMS
		} else {
			reqDeadline = model.DefaultResourceLimits().FileQueryDeadlineMS
		}
	}

	reqCtx, cancel := context.WithTimeout(c.loopCtx, time.Duration(reqDeadline+500)*time.Millisecond)
	if c.searchCancel != nil {
		c.searchCancel()
	}
	c.searchCancel = cancel

	params := protocol.SearchParams{
		QuerySequence:    qSeq,
		Scope:            scope,
		RawQuery:         rawQuery,
		Query:            ast,
		Sort:             sortOrder,
		Limit:            defaultPageSize,
		Cursor:           cursor,
		DeadlineMS:       reqDeadline,
		IncludePathMatch: includePathMatch,
		EnableFuzzy:      enableFuzzy,
	}

	// SeekFS verifies candidate documents on demand. Fill the visible rows
	// first. Complete batches can continue via the ordinary cursor.
	if caps := c.vm.Capabilities.Engine; caps != nil && caps.Platform == "windows" &&
		scope == model.ScopeContent && !isLoadMore && cursor == "" && (sortOrder == "" || sortOrder == model.SortRelevance) {
		params.Limit = contentFirstPage
	}
	engine := c.engine
	rename := c.recentRenameLocked()
	go func() {
		defer cancel()
		started := time.Now()
		batch, err := engine.Search(reqCtx, params)
		if err == nil && len(rename.moved) > 0 {
			batch, err = rename.recheck(reqCtx, engine, params, started, batch)
		}
		// Partial batches cannot expose a cursor. When the index is catching
		// up, show the preview and retain the original 50-result window.
		// Both calls share one deadline and cancellation on new input.
		if params.Limit == contentFirstPage && err == nil && batch != nil && batch.Error == nil &&
			batch.Completion == model.CompletionPartial && len(batch.Items) == contentFirstPage &&
			!batch.Coverage.BudgetExhausted && len(batch.Coverage.FailedSources) == 0 && reqCtx.Err() == nil {
			c.emitInternal(internalEvent{kind: evSearchBatch, querySeq: qSeq, requestID: reqID,
				instanceID: instanceID, scope: scope, preview: true, batch: batch})
			remaining := reqDeadline - int(time.Since(started).Milliseconds())
			if remaining > 0 && reqCtx.Err() == nil {
				params.Limit, params.DeadlineMS = defaultPageSize, remaining
				if full, e := engine.Search(reqCtx, params); e == nil && full != nil && full.Error == nil &&
					(full.Completion == model.CompletionComplete || len(full.Items) >= len(batch.Items)) {
					batch = rename.moved.filter(full)
				}
			}
		}
		c.emitInternal(internalEvent{
			kind:       evSearchBatch,
			querySeq:   qSeq,
			requestID:  reqID,
			instanceID: instanceID,
			scope:      scope,
			isLoadMore: isLoadMore,
			batch:      batch,
			err:        err,
		})
	}()
}

// Cursors, retries and content previews can all share a query sequence.
// A cancelled request must not replace a newer page or clear its spinner.
func (c *Core) acceptSearchEventLocked(ev internalEvent) bool {
	if c.panelHidden || ev.querySeq != c.querySeq {
		return false
	}
	if ev.requestID == "__debounce_fire__" {
		return c.searchTimer != nil
	}
	return ev.requestID != "" && ev.requestID == c.activeRequestID &&
		(ev.instanceID == "" || c.backendInstanceID == "" || ev.instanceID == c.backendInstanceID)
}

func (c *Core) handleSearchBatchEventLocked(ev internalEvent) {
	// Internal debounce trigger fires inside the single-writer loop so state access is 100% race-free.
	if ev.requestID == "__debounce_fire__" {
		c.searchTimer = nil
		if c.panelHidden || c.vm.IsEmptyInput || !c.vm.BackendConnected || c.engine == nil {
			c.vm.LoadingFiles = false
			c.vm.LoadingContent = false
			c.vm.SearchInProgress = false
			return
		}
		c.dispatchEngineSearchLocked(
			c.querySeq,
			ev.scope,
			c.vm.RawQuery,
			c.vm.ParsedQuery,
			c.vm.Sort,
			"",
			c.vm.IncludePathMatch,
			c.vm.EnableFuzzy,
			false,
		)
		return
	}

	if ev.preview {
		if c.activeRequestID == ev.requestID && ev.batch != nil {
			c.vm.ContentResults = appendBoundedResults(nil, ev.batch.Items, maxUIResultCap)
			c.vm.Coverage = ev.batch.Coverage
			c.vm.ResultCount = ev.batch.Count
			c.rebuildFlatResultsLocked()
		}
		return
	}
	c.vm.LoadingFiles = false
	c.vm.LoadingContent = false
	c.vm.SearchInProgress = false
	c.loadingMoreCursor = ""
	if !c.searchStartedAt.IsZero() {
		elapsed := c.opts.Now().Sub(c.searchStartedAt).Milliseconds()
		if elapsed < 1 {
			elapsed = 1
		}
		c.vm.SearchElapsedMs = elapsed
	}
	if c.activeRequestID == ev.requestID {
		c.activeRequestID = ""
	}

	if ev.err != nil {
		if appErr, ok := ev.err.(*model.AppError); ok {
			// AC-QRY-05: On CURSOR_EXPIRED during LoadMore, reset cursor and cleanly re-request page 1!
			if appErr.Code == model.ErrCursorExpired && ev.isLoadMore {
				c.nextCursor = ""
				c.vm.HasMore = false
				c.vm.SearchInProgress = true
				c.setToastLocked("info", i18n.T(c.vm.ActiveLocale, "search.cursor_refresh"))
				if ev.scope == model.ScopeContent {
					c.vm.LoadingContent = true
				} else {
					c.vm.LoadingFiles = true
				}
				c.dispatchEngineSearchLocked(
					c.querySeq, ev.scope, c.vm.RawQuery, c.vm.ParsedQuery,
					c.vm.Sort, "", c.vm.IncludePathMatch, c.vm.EnableFuzzy, false,
				)
				return
			}
			if appErr.Code == model.ErrCancelled {
				return
			}
			c.recordErrorLocked(appErr.Code)
			c.vm.ResultError = appErr
		} else if ev.err == context.Canceled {
			return
		} else {
			c.recordErrorLocked(model.ErrBackendUnavailable)
			c.vm.ResultError = model.NewError(model.ErrBackendUnavailable, ev.err.Error())
		}
		c.rebuildFlatResultsLocked()
		return
	}

	if ev.batch == nil {
		return
	}
	batch := ev.batch

	// Also handle batch-level CURSOR_EXPIRED error cleanly.
	if batch.Error != nil && batch.Error.Code == model.ErrCursorExpired && ev.isLoadMore {
		c.nextCursor = ""
		c.vm.HasMore = false
		c.vm.SearchInProgress = true
		c.setToastLocked("info", i18n.T(c.vm.ActiveLocale, "search.cursor_refresh"))
		if ev.scope == model.ScopeContent {
			c.vm.LoadingContent = true
		} else {
			c.vm.LoadingFiles = true
		}
		c.dispatchEngineSearchLocked(
			c.querySeq, ev.scope, c.vm.RawQuery, c.vm.ParsedQuery,
			c.vm.Sort, "", c.vm.IncludePathMatch, c.vm.EnableFuzzy, false,
		)
		return
	}

	c.vm.ResultError = batch.Error
	c.vm.Coverage = batch.Coverage
	c.vm.ResultCount = batch.Count

	// A partial batch is not a stable basis for appending another page.
	if batch.Completion == model.CompletionPartial {
		c.nextCursor = ""
		c.vm.HasMore = false
	} else {
		c.nextCursor = batch.NextCursor
	}

	// Apply bounded UI 500-item cap (Spec §3.3, §15.2) with deduplication by ResultID.
	if ev.scope == model.ScopeContent {
		if ev.isLoadMore {
			c.vm.ContentResults = appendBoundedResults(c.vm.ContentResults, batch.Items, maxUIResultCap)
		} else {
			c.vm.ContentResults = appendBoundedResults(nil, batch.Items, maxUIResultCap)
		}
		c.vm.HasMore = c.nextCursor != "" && len(c.vm.ContentResults) < maxUIResultCap
	} else {
		if ev.isLoadMore {
			c.rawFileResults = appendBoundedResults(c.rawFileResults, batch.Items, maxUIResultCap)
		} else {
			c.rawFileResults = appendBoundedResults(nil, batch.Items, maxUIResultCap)
		}
		c.vm.HasMore = c.nextCursor != "" && len(c.rawFileResults) < maxUIResultCap
	}

	c.rebuildFlatResultsLocked()
}

func (c *Core) triggerLoadMoreLocked() {
	if c.panelHidden || c.vm.ActiveView != ViewLauncher || c.vm.Surface != model.SurfaceSearch || !c.vm.BackendConnected || c.engine == nil || c.vm.IsEmptyInput || c.nextCursor == "" || c.vm.LoadingFiles || c.vm.LoadingContent {
		return
	}
	// Dedupe rapid scroll-near-bottom triggers for the exact same pagination cursor (v0.1.3).
	if c.loadingMoreCursor == c.nextCursor {
		return
	}
	if c.vm.Scope == model.ScopeApps {
		return
	}
	targetScope := model.ScopeFiles
	if c.vm.Scope == model.ScopeContent {
		if len(c.vm.ContentResults) >= maxUIResultCap {
			c.vm.HasMore = false
			return
		}
		targetScope = model.ScopeContent
		c.vm.LoadingContent = true
		c.vm.SearchInProgress = true
	} else {
		if len(c.rawFileResults) >= maxUIResultCap {
			c.vm.HasMore = false
			return
		}
		c.vm.LoadingFiles = true
		c.vm.SearchInProgress = true
	}
	c.loadingMoreCursor = c.nextCursor
	c.dispatchEngineSearchLocked(
		c.querySeq, targetScope, c.vm.RawQuery, c.vm.ParsedQuery,
		c.vm.Sort, c.nextCursor, c.vm.IncludePathMatch, c.vm.EnableFuzzy, true,
	)
}

func (c *Core) rebuildFlatResultsLocked() {
	if c.vm.IsEmptyInput {
		c.showRecentFilesLocked()
		return
	}
	var flat []model.SearchItem

	switch c.vm.Scope {
	case model.ScopeAll:
		// Fold duplicate app shortcuts/executables ONLY in ScopeAll (Spec QRY-004).
		foldedApps, foldedFiles := FoldDuplicateAppShortcuts(c.vm.AppResults, c.rawFileResults, c.catalog)
		c.vm.FileResults = foldedFiles

		visibleApps := foldedApps
		if !c.vm.AppsExpanded && len(visibleApps) > defaultAppsTopNInAll {
			visibleApps = visibleApps[:defaultAppsTopNInAll]
		}
		flat = make([]model.SearchItem, 0, len(visibleApps)+len(foldedFiles))
		flat = append(flat, visibleApps...)
		flat = append(flat, foldedFiles...)
		flat = append(flat, c.vm.CommandResults...)

	case model.ScopeApps:
		flat = c.vm.AppResults

	case model.ScopeFiles:
		// Spec QRY-004: ScopeFiles shows original files without folding app shortcuts.
		c.vm.FileResults = c.rawFileResults
		flat = c.vm.FileResults

	case model.ScopeContent:
		flat = c.vm.ContentResults
	}

	if len(flat) > maxUIResultCap {
		flat = flat[:maxUIResultCap]
	}
	c.vm.FlatResults = flat
	c.vm.ResultCount.Shown = len(flat)

	// Spec QRY-005: Retain stable SelectedResultID across incremental arrivals / re-ordering!
	if len(flat) == 0 {
		if !c.userMovedSelect {
			c.vm.SelectedResultID = ""
		}
		return
	}
	if c.vm.SelectedResultID != "" {
		for _, item := range flat {
			if item.ResultID == c.vm.SelectedResultID {
				return // Retained!
			}
		}
		// If user explicitly moved selection and that target vanished, DO NOT silently jump to another item
		// so Enter never launches an unintended replacement target (AC-QRY-06)!
		if c.userMovedSelect {
			return
		}
	}
	c.vm.SelectedResultID = flat[0].ResultID
}

func (c *Core) moveSelectionLocked(delta int) {
	if len(c.vm.FlatResults) == 0 || delta == 0 {
		return
	}
	c.userMovedSelect = true
	idx := -1
	for i, item := range c.vm.FlatResults {
		if item.ResultID == c.vm.SelectedResultID {
			idx = i
			break
		}
	}
	if idx < 0 {
		if delta > 0 {
			c.vm.SelectedResultID = c.vm.FlatResults[0].ResultID
		} else {
			c.vm.SelectedResultID = c.vm.FlatResults[len(c.vm.FlatResults)-1].ResultID
		}
		return
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(c.vm.FlatResults) {
		next = len(c.vm.FlatResults) - 1
	}
	c.vm.SelectedResultID = c.vm.FlatResults[next].ResultID
}

func (c *Core) fileDebounce() time.Duration {
	if c.opts.FileDebounceOverride != nil {
		return *c.opts.FileDebounceOverride
	}
	ms := c.config.Advanced.FileDebounceMS
	if ms <= 0 {
		ms = 80
	}
	return time.Duration(ms) * time.Millisecond
}

func (c *Core) contentDebounce() time.Duration {
	if c.opts.ContentDebounceOverride != nil {
		return *c.opts.ContentDebounceOverride
	}
	ms := c.config.Advanced.ContentDebounceMS
	if ms <= 0 {
		ms = 150
	}
	return time.Duration(ms) * time.Millisecond
}

func appendBoundedResults(existing []model.SearchItem, incoming []model.SearchItem, capLimit int) []model.SearchItem {
	n := min(len(existing), capLimit)
	limit := min(n+len(incoming), capLimit)
	out := make([]model.SearchItem, n, limit)
	copy(out, existing[:n])
	seen := make(map[string]struct{}, limit)
	for i := range out {
		seen[out[i].ResultID] = struct{}{}
	}
	for _, it := range incoming {
		if len(out) >= capLimit {
			break
		}
		if _, dup := seen[it.ResultID]; dup {
			continue
		}
		seen[it.ResultID] = struct{}{}
		out = append(out, it)
	}
	return out
}
