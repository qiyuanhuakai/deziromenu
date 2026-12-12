package core

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Search executes a filename or content query against the current immutable index generation.
// Guarantees (Spec QRY-001..005, TXT-004..005):
// - Applies ALL Query AST filters BEFORE top-K selection.
// - Stable tie-breaker by OpaqueEntryID across pages.
// - End-to-end ctx cancellation & deadline enforcement.
// - Stateless TTL-bounded cursor validation (60s TTL; CURSOR_EXPIRED on generation/policy/epoch/sort change).
// - Partial results NEVER emit a NextCursor.
// - Distinguishes zero-match from unconfigured, building, offline, permission-denied, or corrupt sources.
func (e *Engine) Search(ctx context.Context, req model.SearchRequest) model.SearchBatch {
	if req.Limit <= 0 {
		req.Limit = protocol.DefaultBatchLimit
	}
	if req.Limit > protocol.MaxBatchLimit {
		req.Limit = protocol.MaxBatchLimit
	}
	if req.Sort == "" {
		req.Sort = model.SortRelevance
	}
	if req.DeadlineMS <= 0 {
		if req.Scope == model.ScopeContent {
			req.DeadlineMS = e.limits.ContentQueryDeadlineMS
		} else {
			req.DeadlineMS = e.limits.FileQueryDeadlineMS
		}
	}

	qctx, cancel := context.WithTimeout(ctx, time.Duration(req.DeadlineMS)*time.Millisecond)
	defer cancel()

	// Snapshot latest policy/epoch for revocation fencing (Spec TXT-005).
	e.mu.RLock()
	curPolRev := e.policyRevision
	curContentEpoch := e.contentEpoch
	hasAnySource := len(e.sources) > 0
	hasContentSource := false
	for _, sr := range e.sources {
		if sr.source.ContentPolicy.Enabled {
			hasContentSource = true
			break
		}
	}
	cov := e.buildSourceCoverageLocked(req.Scope)
	e.mu.RUnlock()

	provider := "files"
	if req.Scope == model.ScopeContent {
		provider = "content"
	}

	baseBatch := model.SearchBatch{
		RequestID:               req.RequestID,
		QuerySequence:           req.QuerySequence,
		Provider:                provider,
		EffectivePolicyRevision: curPolRev,
		ContentEpoch:            curContentEpoch,
		Items:                   []model.SearchItem{},
		Completion:              model.CompletionComplete,
		Coverage:                cov,
		Count:                   model.ResultCount{Kind: model.CountExact},
	}

	if req.Scope == model.ScopeContent && !hasContentSource {
		baseBatch.Completion = model.CompletionError
		baseBatch.Coverage = model.Coverage{
			Complete: false,
			State:    model.CoverageUnconfigured,
			Hint:     "Select at least one content directory to enable full-text search",
		}
		baseBatch.Error = model.NewError(model.ErrContentNotConfigured, "no content search directories are configured")
		return baseBatch
	}

	if !hasAnySource {
		baseBatch.Coverage = model.Coverage{
			Complete: false,
			State:    model.CoverageUnconfigured,
			Hint:     "Add a search location to index files",
		}
		return baseBatch
	}

	// Never run an unconstrained empty query sweep unless filters are explicitly provided (Spec §3.1).
	if req.Query.IsEmpty() {
		zero := int64(0)
		baseBatch.Count = model.ResultCount{Matched: &zero, Shown: 0, Kind: model.CountExact}
		return baseBatch
	}

	snap, rid := e.acquireCurrentSnapshot(cancel)
	if snap == nil {
		baseBatch.Completion = model.CompletionError
		baseBatch.Error = model.NewError(model.ErrBackendUnavailable, "index snapshot unavailable")
		return baseBatch
	}
	defer snap.Release(rid)

	baseBatch.SnapshotGeneration = snap.Generation

	// Validate pagination cursor if provided (Spec QRY-005, AC-QRY-05, AC-QRY-08).
	offset := 0
	if req.Cursor != "" {
		ttl := time.Duration(e.limits.CursorTTLSec) * time.Second
		cur, appErr := DecodeAndValidateCursor(req.Cursor, req, snap.Generation, curPolRev, curContentEpoch, ttl, time.Now())
		if appErr != nil {
			baseBatch.Completion = model.CompletionError
			baseBatch.Error = appErr
			return baseBatch
		}
		offset = cur.Offset
	}

	if req.Scope == model.ScopeContent {
		return e.searchContent(qctx, req, snap, curPolRev, curContentEpoch, offset, baseBatch)
	}
	return e.searchFilenames(qctx, req, snap, curPolRev, offset, baseBatch)
}

type scoredEntry struct {
	entry        IndexedEntry
	score        float64
	matchedField string
	nameHL       []model.TextRange
	pathHL       []model.TextRange
}

func (e *Engine) searchFilenames(
	ctx context.Context,
	req model.SearchRequest,
	snap *Snapshot,
	curPolRev uint64,
	offset int,
	batch model.SearchBatch,
) model.SearchBatch {
	// Step 1: Narrow candidate doc IDs via mmap-backed trigram index when possible (cached in 32 MiB LRU).
	candidates, usedIndex := e.narrowNameCandidates(req, snap)

	var matches []scoredEntry
	checkEntry := func(ent IndexedEntry) bool {
		// Apply ALL Query AST filters BEFORE top-K selection (Spec QRY-003, AC-QRY-01).
		var szPtr *int64
		if !ent.FileRef.IsDir && ent.FileRef.FileVersion.SizeKnown {
			sz := ent.FileRef.FileVersion.SizeBytes
			szPtr = &sz
		}
		var modPtr *time.Time
		if ent.FileRef.FileVersion.ModTimeUnixNano > 0 {
			mt := time.Unix(0, ent.FileRef.FileVersion.ModTimeUnixNano)
			modPtr = &mt
		}
		fc := query.FilterCandidate{
			Name:          ent.Name,
			NativePath:    ent.FileRef.CurrentNativePath,
			IsDir:         ent.FileRef.IsDir,
			CaseSensitive: ent.CaseSensitive,
			SizeBytes:     szPtr,
			ModTime:       modPtr,
		}
		if !query.MatchesFilters(fc, req.Query.Filters) {
			return true
		}

		ok, score, field, nameHL, pathHL := matchFilenameAST(ent, req.Query, req.IncludePathMatch, req.EnableFuzzy)
		if !ok {
			return true
		}
		matches = append(matches, scoredEntry{
			entry:        ent,
			score:        score,
			matchedField: field,
			nameHL:       nameHL,
			pathHL:       pathHL,
		})
		return true
	}

	if usedIndex {
		for i, docID := range candidates {
			if i&1023 == 0 && ctx.Err() != nil {
				return finishInterruptedBatch(ctx, batch)
			}
			if int(docID) < len(snap.Entries) {
				checkEntry(snap.Entries[docID])
			}
		}
	} else {
		for i := range snap.Entries {
			if i&1023 == 0 && ctx.Err() != nil {
				return finishInterruptedBatch(ctx, batch)
			}
			checkEntry(snap.Entries[i])
		}
	}

	if ctx.Err() != nil {
		return finishInterruptedBatch(ctx, batch)
	}

	// Revocation fence before returning results (Spec TXT-005).
	e.mu.RLock()
	latestPolRev := e.policyRevision
	e.mu.RUnlock()
	if latestPolRev != curPolRev {
		batch.Completion = model.CompletionPartial
		batch.Coverage.Complete = false
		batch.Coverage.Partial = true
		batch.NextCursor = ""
		return batch
	}

	// Sort with deterministic tie-breaker on OpaqueEntryID (Spec QRY-004).
	sortScoredEntries(matches, req.Sort)

	totalMatched := int64(len(matches))
	if offset >= len(matches) {
		batch.Items = []model.SearchItem{}
		batch.Count = model.ResultCount{Matched: &totalMatched, Shown: 0, Kind: model.CountExact}
		return batch
	}
	end := offset + req.Limit
	if end > len(matches) {
		end = len(matches)
	}
	page := matches[offset:end]
	items := make([]model.SearchItem, 0, len(page))
	for _, m := range page {
		items = append(items, entryToSearchItem(m))
	}

	batch.Items = items
	batch.Count = model.ResultCount{Matched: &totalMatched, Shown: len(items), Kind: model.CountExact}
	if end < len(matches) {
		batch.NextCursor = EncodeCursor(SearchCursor{
			QueryHash:          ComputeQueryHash(req),
			SnapshotGeneration: snap.Generation,
			PolicyRevision:     curPolRev,
			ContentEpoch:       snap.ContentEpoch,
			Offset:             end,
			IssuedAtUnix:       time.Now().Unix(),
		})
	}
	return batch
}

func (e *Engine) narrowNameCandidates(req model.SearchRequest, snap *Snapshot) ([]uint32, bool) {
	if snap.NameTrigrams == nil || req.IncludePathMatch || req.EnableFuzzy {
		return nil, false
	}
	// Collect mandatory terms/phrases with >= 3 UTF-8 bytes.
	var indexedNeedles []string
	for _, t := range req.Query.Terms {
		f := FoldMatchKey(t)
		if len(f) >= 3 {
			indexedNeedles = append(indexedNeedles, f)
		}
	}
	for _, p := range req.Query.Phrases {
		f := FoldMatchKey(p)
		if len(f) >= 3 {
			indexedNeedles = append(indexedNeedles, f)
		}
	}
	if len(indexedNeedles) == 0 {
		return nil, false
	}

	cacheKey := fmt.Sprintf("g%d:%s", snap.Generation, strings.Join(indexedNeedles, "\x00"))
	if cached, ok := e.nameQueryCache.Get(cacheKey); ok {
		return cached, true
	}

	var cur []uint32
	for i, needle := range indexedNeedles {
		ids, used := snap.NameTrigrams.Query(needle)
		if !used {
			return nil, false
		}
		if i == 0 {
			cur = ids
		} else {
			cur = IntersectSortedUint32(cur, ids)
		}
		if len(cur) == 0 {
			break
		}
	}
	e.nameQueryCache.Put(cacheKey, cur, int64(len(cur)*4+len(cacheKey)+64))
	return cur, true
}

type scoredContent struct {
	doc       model.ContentDocument
	entry     IndexedEntry
	score     float64
	snippets  []model.Snippet
	truncated bool
}

func (e *Engine) searchContent(
	ctx context.Context,
	req model.SearchRequest,
	snap *Snapshot,
	curPolRev, curContentEpoch uint64,
	offset int,
	batch model.SearchBatch,
) model.SearchBatch {
	// Determine mandatory needles.
	var needles []string
	for _, p := range req.Query.Phrases {
		if p != "" {
			needles = append(needles, FoldMatchKey(p))
		}
	}
	for _, t := range req.Query.Terms {
		if t != "" {
			needles = append(needles, FoldMatchKey(t))
		}
	}

	// Narrow candidate content documents via mmap-backed content trigram index.
	// CJK 1-2 char / short term fallback: when trigram index cannot narrow, scan within strict budget and mark partial if truncated (Spec TXT-004, AC-TXT-07).
	var candidateDocIDs []uint32
	shortQueryFallback := false
	usedTrigram := false

	if snap.ContentTrigrams != nil && len(needles) > 0 {
		var indexed []string
		for _, n := range needles {
			// Single CJK rune is 3 UTF-8 bytes, but very broad single-char CJK or 1-2 byte ASCII triggers bounded verification.
			if len(n) >= 3 && utf8.RuneCountInString(n) >= 2 {
				indexed = append(indexed, n)
			}
		}
		if len(indexed) > 0 {
			usedTrigram = true
			for i, n := range indexed {
				ids, ok := snap.ContentTrigrams.Query(n)
				if !ok {
					usedTrigram = false
					break
				}
				if i == 0 {
					candidateDocIDs = ids
				} else {
					candidateDocIDs = IntersectSortedUint32(candidateDocIDs, ids)
				}
				if len(candidateDocIDs) == 0 {
					break
				}
			}
		}
	}

	if !usedTrigram {
		shortQueryFallback = true
		candidateDocIDs = make([]uint32, 0, len(snap.ContentDocs))
		for i := range snap.ContentDocs {
			candidateDocIDs = append(candidateDocIDs, uint32(i))
		}
	}

	// Candidate verification budgets (Spec TXT-004):
	// max 1000 candidates / 128 MiB raw / 32 MiB extracted / ctx deadline (whichever hits first -> partial, NO NextCursor!).
	maxCandidates := e.limits.MaxVerifyCandidates
	if maxCandidates <= 0 {
		maxCandidates = 1000
	}
	maxRaw := e.limits.MaxVerifyRawBytes
	if maxRaw <= 0 {
		maxRaw = 128 << 20
	}
	maxExtracted := e.limits.MaxVerifyExtractedBytes
	if maxExtracted <= 0 {
		maxExtracted = 32 << 20
	}

	var (
		checkedCandidates int
		rawReadBytes      int64
		extractedBytes    int64
		budgetHit         bool
		deadlineHit       bool
		anyTruncated      bool
		results           []scoredContent
	)

	e.mu.RLock()
	allSources := e.sourceSliceLocked()
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	e.mu.RUnlock()

	for _, docID := range candidateDocIDs {
		if ctx.Err() != nil {
			if ctx.Err() == context.Canceled {
				return finishInterruptedBatch(ctx, batch)
			}
			deadlineHit = true
			break
		}
		if int(docID) >= len(snap.ContentDocs) {
			continue
		}
		rec := snap.ContentDocs[docID]
		doc := rec.Document

		// Enforce content_epoch and status fencing: stale/error/revoked docs NEVER match (Spec TXT-005).
		if doc.ContentEpoch != curContentEpoch {
			continue
		}
		if doc.Status != model.ContentStatusIndexed && doc.Status != model.ContentStatusTruncated {
			continue
		}

		// Re-check effective content scope (latest revocation wins over older snapshot, Spec TXT-005).
		cm := EffectiveContentScope(doc.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
		if !cm.Eligible || cm.Source.Incarnation != doc.SourceIncarnation {
			continue
		}

		// Look up corresponding filename entry for metadata/filters.
		entIdx, hasEnt := snap.EntryByOpaqueID[doc.FileRef.OpaqueEntryID]
		var ent IndexedEntry
		if hasEnt && int(entIdx) < len(snap.Entries) {
			ent = snap.Entries[entIdx]
		} else {
			name := doc.FileRef.CurrentNativePath
			if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
				name = name[idx+1:]
			}
			ent = IndexedEntry{
				FileRef: doc.FileRef,
				Name:    name,
			}
		}

		// Apply ALL Query AST filters BEFORE verification/top-K (Spec QRY-003, AC-QRY-01).
		var szPtr *int64
		if doc.SourceVersion.SizeKnown {
			sz := doc.SourceVersion.SizeBytes
			szPtr = &sz
		}
		var modPtr *time.Time
		if doc.SourceVersion.ModTimeUnixNano > 0 {
			mt := time.Unix(0, doc.SourceVersion.ModTimeUnixNano)
			modPtr = &mt
		}
		fc := query.FilterCandidate{
			Name:          ent.Name,
			NativePath:    doc.FileRef.CurrentNativePath,
			IsDir:         false,
			CaseSensitive: ent.CaseSensitive,
			SizeBytes:     szPtr,
			ModTime:       modPtr,
		}
		if !query.MatchesFilters(fc, req.Query.Filters) {
			continue
		}

		// Check verification budgets BEFORE opening/extracting candidate (Spec TXT-004).
		if checkedCandidates >= maxCandidates || rawReadBytes >= maxRaw || extractedBytes >= maxExtracted {
			budgetHit = true
			break
		}
		checkedCandidates++

		// Handle-bound freshness & access verification (Spec TXT-003, TXT-005, AC-TXT-06, AC-TXT-09).
		fresh, _, verr := e.extractor.VerifyVersion(ctx, doc.FileRef.CurrentNativePath, cm.AllowedRoot, doc.SourceVersion)
		if verr != nil {
			if ctx.Err() != nil {
				if ctx.Err() == context.Canceled {
					return finishInterruptedBatch(ctx, batch)
				}
				deadlineHit = true
				break
			}
			// File deleted or permissions revoked: mark stale immediately and exclude from results!
			e.markContentDocStale(doc.FileRef.OpaqueEntryID)
			continue
		}
		if !fresh {
			// File changed (including same-size + preserved-mtime edit!): mark stale and re-queue, NEVER serve stale content!
			e.markContentDocStale(doc.FileRef.OpaqueEntryID)
			e.enqueueContentTask(contentTask{
				entryOpaqueID:     doc.FileRef.OpaqueEntryID,
				nativePath:        doc.FileRef.CurrentNativePath,
				allowedRoot:       cm.AllowedRoot,
				sourceID:          cm.Source.SourceID,
				sourceIncarnation: cm.Source.Incarnation,
				policyRevision:    curPolRev,
				contentEpoch:      curContentEpoch,
				profileHash:       cm.ProfileHash,
				policy:            cm.Source.ContentPolicy,
			})
			continue
		}

		// Re-extract via bounded interactive-priority extractor to verify exact phrase/AND match and build snippets (Spec TXT-004).
		out, exErr := e.extractor.Extract(ctx, ExtractInput{
			NativePath:            doc.FileRef.CurrentNativePath,
			AllowedRoot:           cm.AllowedRoot,
			Encoding:              cm.Source.ContentPolicy.ExplicitEncoding,
			FormatGroups:          cm.Source.ContentPolicy.FormatGroups,
			MaxPlainRawBytes:      cm.Source.ContentPolicy.MaxPlainRawBytes,
			MaxPlainTextBytes:     cm.Source.ContentPolicy.MaxPlainTextBytes,
			MaxContainerRawBytes:  cm.Source.ContentPolicy.MaxContainerRawBytes,
			MaxContainerTextBytes: cm.Source.ContentPolicy.MaxContainerTextBytes,
			Priority:              PriorityInteractive,
		})
		if exErr != nil {
			if ctx.Err() != nil {
				if ctx.Err() == context.Canceled {
					return finishInterruptedBatch(ctx, batch)
				}
				deadlineHit = true
				break
			}
			continue
		}
		if out == nil || (out.Status != model.ContentStatusIndexed && out.Status != model.ContentStatusTruncated) {
			continue
		}

		rawReadBytes += out.IndexedBytes
		extractedBytes += int64(len(out.Text))

		// Verify extracted version still matches indexed fingerprint (guards TOCTOU race).
		if doc.SourceVersion.Fingerprint != "" && out.Version.Fingerprint != "" && out.Version.Fingerprint != doc.SourceVersion.Fingerprint {
			e.markContentDocStale(doc.FileRef.OpaqueEntryID)
			continue
		}

		matched, score := matchContentTextAST(FoldMatchKey(out.Text), req.Query)
		if !matched {
			continue
		}

		// Build or retrieve bounded snippets (max 2, ~160-240 runes; Spec TXT-004).
		snipKey := fmt.Sprintf("%s:%s:%s", doc.FileRef.OpaqueEntryID, doc.SourceVersion.Fingerprint, ComputeQueryHash(req))
		snips, ok := e.snippetCache.Get(snipKey)
		if !ok {
			snips = e.extractor.BuildSnippets(out, req.Query.Terms, req.Query.Phrases, 2)
			var snipBytes int64 = 64
			for _, sn := range snips {
				snipBytes += int64(len(sn.Text) + 32)
			}
			e.snippetCache.Put(snipKey, snips, snipBytes)
		}

		if doc.Coverage.Truncated || out.Truncated {
			anyTruncated = true
		}
		results = append(results, scoredContent{
			doc:       doc,
			entry:     ent,
			score:     score,
			snippets:  snips,
			truncated: doc.Coverage.Truncated || out.Truncated,
		})
	}

	// Revocation fence right before response emission (Spec TXT-005).
	e.mu.RLock()
	latestPolRev := e.policyRevision
	latestCE := e.contentEpoch
	e.mu.RUnlock()
	if latestPolRev != curPolRev || latestCE != curContentEpoch {
		batch.Completion = model.CompletionPartial
		batch.Coverage.Complete = false
		batch.Coverage.Partial = true
		batch.NextCursor = ""
		return batch
	}

	sortScoredContent(results, req.Sort)

	isPartial := budgetHit || deadlineHit
	if shortQueryFallback && isPartial {
		batch.Coverage.Hint = "Short query reached candidate verification budget; add more characters or filter by location/type"
	}

	totalMatched := int64(len(results))
	if offset >= len(results) {
		batch.Items = []model.SearchItem{}
	} else {
		end := offset + req.Limit
		if end > len(results) {
			end = len(results)
		}
		page := results[offset:end]
		items := make([]model.SearchItem, 0, len(page))
		for _, r := range page {
			items = append(items, contentToSearchItem(r))
		}
		batch.Items = items
		// Spec QRY-005, TXT-004, AC-TXT-07: NEVER return an ordinary NextCursor when result is partial!
		if !isPartial && end < len(results) {
			batch.NextCursor = EncodeCursor(SearchCursor{
				QueryHash:          ComputeQueryHash(req),
				SnapshotGeneration: snap.Generation,
				PolicyRevision:     curPolRev,
				ContentEpoch:       curContentEpoch,
				Offset:             end,
				IssuedAtUnix:       time.Now().Unix(),
			})
		}
	}

	batch.Coverage.CheckedCandidates = checkedCandidates
	batch.Coverage.Truncated = anyTruncated

	if deadlineHit {
		batch.Completion = model.CompletionDeadlineExceeded
		batch.Coverage.Complete = false
		batch.Coverage.Partial = true
		batch.Coverage.BudgetExhausted = true
		batch.Coverage.State = model.CoverageBudgetExhausted
		batch.NextCursor = ""
		batch.Count = model.ResultCount{Shown: len(batch.Items), Kind: model.CountUnknown}
	} else if budgetHit {
		batch.Completion = model.CompletionPartial
		batch.Coverage.Complete = false
		batch.Coverage.Partial = true
		batch.Coverage.BudgetExhausted = true
		batch.Coverage.State = model.CoverageBudgetExhausted
		batch.NextCursor = ""
		batch.Count = model.ResultCount{Shown: len(batch.Items), Kind: model.CountEstimated}
	} else {
		if anyTruncated && batch.Coverage.Complete {
			batch.Coverage.State = model.CoverageContentTruncated
		}
		batch.Count = model.ResultCount{Matched: &totalMatched, Shown: len(batch.Items), Kind: model.CountExact}
	}
	return batch
}

func (e *Engine) markContentDocStale(entryOpaqueID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if doc, ok := e.contentDocs[entryOpaqueID]; ok {
		if doc.Status != model.ContentStatusStale {
			doc.Status = model.ContentStatusStale
			for _, sid := range doc.FileRef.SourceMemberships {
				if sr, ok := e.sources[sid]; ok {
					sr.status.Counts.StaleContent++
				}
			}
		}
	}
}

func (e *Engine) buildSourceCoverageLocked(scope model.SearchScope) model.Coverage {
	cov := model.Coverage{
		Complete: true,
		State:    model.CoverageComplete,
	}
	for id, sr := range e.sources {
		if scope == model.ScopeContent && !sr.source.ContentPolicy.Enabled {
			continue
		}
		if scope != model.ScopeContent && !sr.source.NamePolicy.Enabled {
			continue
		}
		switch sr.status.State {
		case model.SourceStateScanning, model.SourceStateRebuilding, model.SourceStateCatchingUp:
			cov.Complete = false
			cov.Building = true
			cov.BuildingSources = append(cov.BuildingSources, id)
		case model.SourceStateOffline:
			cov.Complete = false
			cov.OfflineSources = append(cov.OfflineSources, id)
		case model.SourceStatePermissionDenied, model.SourceStateDegraded, model.SourceStateCorrupt, model.SourceStateError:
			cov.Complete = false
			cov.FailedSources = append(cov.FailedSources, id)
		}
	}
	if len(cov.FailedSources) > 0 || len(cov.OfflineSources) > 0 {
		cov.State = model.CoveragePartialSourceError
	} else if cov.Building {
		cov.State = model.CoverageBuilding
	}
	return cov
}

func finishInterruptedBatch(ctx context.Context, batch model.SearchBatch) model.SearchBatch {
	batch.NextCursor = ""
	if ctx.Err() == context.DeadlineExceeded {
		batch.Completion = model.CompletionDeadlineExceeded
		batch.Error = model.NewError(model.ErrDeadlineExceeded, "search deadline exceeded")
	} else {
		batch.Completion = model.CompletionCancelled
		batch.Error = model.NewError(model.ErrCancelled, "search cancelled")
	}
	batch.Coverage.Complete = false
	batch.Coverage.Partial = true
	return batch
}

func matchFilenameAST(ent IndexedEntry, ast model.QueryAST, includePath, enableFuzzy bool) (bool, float64, string, []model.TextRange, []model.TextRange) {
	if len(ast.Terms) == 0 && len(ast.Phrases) == 0 && len(ast.OrGroups) == 0 {
		return true, 1.0, "filter", nil, nil
	}

	var score float64
	var nameHL []model.TextRange
	var pathHL []model.TextRange
	matchedPath := false

	matchOne := func(needle string, isPhrase bool) (bool, float64) {
		f := FoldMatchKey(needle)
		if idx := strings.Index(ent.NameFold, f); idx >= 0 {
			rs := utf8.RuneCountInString(ent.NameFold[:idx])
			rl := utf8.RuneCountInString(f)
			nameHL = append(nameHL, model.TextRange{Start: rs, End: rs + rl})
			bonus := 10.0
			if ent.NameFold == f {
				bonus = 100.0
			} else if idx == 0 {
				bonus = 50.0
			}
			if isPhrase {
				bonus += 15.0
			}
			return true, bonus
		}
		if includePath {
			if idx := strings.Index(ent.PathFold, f); idx >= 0 {
				rs := utf8.RuneCountInString(ent.PathFold[:idx])
				rl := utf8.RuneCountInString(f)
				pathHL = append(pathHL, model.TextRange{Start: rs, End: rs + rl})
				matchedPath = true
				return true, 3.0
			}
		}
		if enableFuzzy && !isPhrase {
			if ok, fscore := fuzzySubsequenceMatch(ent.NameFold, f); ok {
				return true, fscore
			}
		}
		return false, 0
	}

	for _, p := range ast.Phrases {
		ok, s := matchOne(p, true)
		if !ok {
			return false, 0, "", nil, nil
		}
		score += s
	}
	for _, t := range ast.Terms {
		ok, s := matchOne(t, false)
		if !ok {
			return false, 0, "", nil, nil
		}
		score += s
	}
	for _, grp := range ast.OrGroups {
		bestGrp := 0.0
		grpOK := false
		for _, alt := range grp {
			if ok, s := matchOne(alt, false); ok {
				grpOK = true
				if s > bestGrp {
					bestGrp = s
				}
			}
		}
		if !grpOK {
			return false, 0, "", nil, nil
		}
		score += bestGrp
	}

	field := "name"
	if matchedPath && len(nameHL) == 0 {
		field = "path"
	} else if matchedPath {
		field = "name+path"
	}
	return true, score, field, nameHL, pathHL
}

func matchContentTextAST(foldedText string, ast model.QueryAST) (bool, float64) {
	if len(ast.Terms) == 0 && len(ast.Phrases) == 0 && len(ast.OrGroups) == 0 {
		return true, 1.0
	}
	var score float64
	for _, p := range ast.Phrases {
		f := FoldMatchKey(p)
		cnt := strings.Count(foldedText, f)
		if cnt == 0 {
			return false, 0
		}
		score += 30.0 + float64(min(cnt, 10))*2.0
	}
	for _, t := range ast.Terms {
		f := FoldMatchKey(t)
		cnt := strings.Count(foldedText, f)
		if cnt == 0 {
			return false, 0
		}
		score += 10.0 + float64(min(cnt, 10))
	}
	for _, grp := range ast.OrGroups {
		grpOK := false
		best := 0.0
		for _, alt := range grp {
			f := FoldMatchKey(alt)
			cnt := strings.Count(foldedText, f)
			if cnt > 0 {
				grpOK = true
				s := 8.0 + float64(min(cnt, 10))
				if s > best {
					best = s
				}
			}
		}
		if !grpOK {
			return false, 0
		}
		score += best
	}
	return true, score
}

func fuzzySubsequenceMatch(haystack, needle string) (bool, float64) {
	hr := []rune(haystack)
	nr := []rune(needle)
	if len(nr) == 0 || len(nr) > len(hr) {
		return false, 0
	}
	hi := 0
	consec := 0
	score := 1.0
	for _, r := range nr {
		found := false
		for hi < len(hr) {
			if hr[hi] == r {
				found = true
				consec++
				score += float64(consec) * 0.5
				hi++
				break
			}
			consec = 0
			hi++
		}
		if !found {
			return false, 0
		}
	}
	return true, score
}

func sortScoredEntries(items []scoredEntry, order model.SortOrder) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch order {
		case model.SortNameAsc:
			if a.entry.NameFold != b.entry.NameFold {
				return a.entry.NameFold < b.entry.NameFold
			}
		case model.SortNameDesc:
			if a.entry.NameFold != b.entry.NameFold {
				return a.entry.NameFold > b.entry.NameFold
			}
		case model.SortModifiedDesc:
			if a.entry.FileRef.FileVersion.ModTimeUnixNano != b.entry.FileRef.FileVersion.ModTimeUnixNano {
				return a.entry.FileRef.FileVersion.ModTimeUnixNano > b.entry.FileRef.FileVersion.ModTimeUnixNano
			}
		case model.SortModifiedAsc:
			if a.entry.FileRef.FileVersion.ModTimeUnixNano != b.entry.FileRef.FileVersion.ModTimeUnixNano {
				return a.entry.FileRef.FileVersion.ModTimeUnixNano < b.entry.FileRef.FileVersion.ModTimeUnixNano
			}
		case model.SortSizeDesc:
			// Folders/unknown sizes always sort to the end (Spec QRY-004).
			aKnown := !a.entry.FileRef.IsDir && a.entry.FileRef.FileVersion.SizeKnown
			bKnown := !b.entry.FileRef.IsDir && b.entry.FileRef.FileVersion.SizeKnown
			if aKnown != bKnown {
				return aKnown
			}
			if aKnown && a.entry.FileRef.FileVersion.SizeBytes != b.entry.FileRef.FileVersion.SizeBytes {
				return a.entry.FileRef.FileVersion.SizeBytes > b.entry.FileRef.FileVersion.SizeBytes
			}
		case model.SortSizeAsc:
			aKnown := !a.entry.FileRef.IsDir && a.entry.FileRef.FileVersion.SizeKnown
			bKnown := !b.entry.FileRef.IsDir && b.entry.FileRef.FileVersion.SizeKnown
			if aKnown != bKnown {
				return aKnown
			}
			if aKnown && a.entry.FileRef.FileVersion.SizeBytes != b.entry.FileRef.FileVersion.SizeBytes {
				return a.entry.FileRef.FileVersion.SizeBytes < b.entry.FileRef.FileVersion.SizeBytes
			}
		default: // SortRelevance
			if a.score != b.score {
				return a.score > b.score
			}
			if len(a.entry.Name) != len(b.entry.Name) {
				return len(a.entry.Name) < len(b.entry.Name)
			}
		}
		// Stable deterministic tie-breaker (Spec QRY-004).
		return a.entry.FileRef.OpaqueEntryID < b.entry.FileRef.OpaqueEntryID
	})
}

func sortScoredContent(items []scoredContent, order model.SortOrder) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch order {
		case model.SortNameAsc:
			if a.entry.NameFold != b.entry.NameFold {
				return a.entry.NameFold < b.entry.NameFold
			}
		case model.SortNameDesc:
			if a.entry.NameFold != b.entry.NameFold {
				return a.entry.NameFold > b.entry.NameFold
			}
		case model.SortModifiedDesc:
			if a.doc.SourceVersion.ModTimeUnixNano != b.doc.SourceVersion.ModTimeUnixNano {
				return a.doc.SourceVersion.ModTimeUnixNano > b.doc.SourceVersion.ModTimeUnixNano
			}
		case model.SortModifiedAsc:
			if a.doc.SourceVersion.ModTimeUnixNano != b.doc.SourceVersion.ModTimeUnixNano {
				return a.doc.SourceVersion.ModTimeUnixNano < b.doc.SourceVersion.ModTimeUnixNano
			}
		case model.SortSizeDesc:
			if a.doc.SourceVersion.SizeBytes != b.doc.SourceVersion.SizeBytes {
				return a.doc.SourceVersion.SizeBytes > b.doc.SourceVersion.SizeBytes
			}
		case model.SortSizeAsc:
			if a.doc.SourceVersion.SizeBytes != b.doc.SourceVersion.SizeBytes {
				return a.doc.SourceVersion.SizeBytes < b.doc.SourceVersion.SizeBytes
			}
		default:
			if a.score != b.score {
				return a.score > b.score
			}
		}
		return a.doc.FileRef.OpaqueEntryID < b.doc.FileRef.OpaqueEntryID
	})
}

func entryToSearchItem(m scoredEntry) model.SearchItem {
	ent := m.entry
	fr := ent.FileRef
	kind := model.ItemKindFile
	actions := []model.ActionKind{model.ActionOpen, model.ActionReveal, model.ActionCopyPath, model.ActionAddToLauncher}
	if fr.IsDir {
		kind = model.ItemKindFolder
		actions = []model.ActionKind{model.ActionOpen, model.ActionReveal, model.ActionCopyPath}
	}
	var szPtr *int64
	if !fr.IsDir && fr.FileVersion.SizeKnown {
		sz := fr.FileVersion.SizeBytes
		szPtr = &sz
	}
	var modPtr *time.Time
	if fr.FileVersion.ModTimeUnixNano > 0 {
		mt := time.Unix(0, fr.FileVersion.ModTimeUnixNano)
		modPtr = &mt
	}
	dispPath := ent.ParentPath
	if disp, lossless := osDisplayPath(fr.CurrentNativePathBytes, ent.ParentPath); !lossless {
		dispPath = disp
	}
	return model.SearchItem{
		ResultID:    "file:" + fr.OpaqueEntryID,
		Provider:    "files",
		Kind:        kind,
		TargetRef:   model.TargetRef{Kind: kind, FileRef: &fr, OpaqueTargetID: fr.OpaqueEntryID},
		DisplayName: ent.Name,
		DisplayPath: dispPath,
		NativePath:  fr.CurrentNativePath,
		Type:        ent.TypeGroup,
		Extension:   ent.Extension,
		SizeBytes:   szPtr,
		ModTime:     modPtr,
		Offline:     fr.IsOffline,
		AvailableActions: actions,
		MatchInfo: model.MatchInfo{
			Score:          m.score,
			MatchedField:   m.matchedField,
			NameHighlights: m.nameHL,
			PathHighlights: m.pathHL,
		},
	}
}

func contentToSearchItem(r scoredContent) model.SearchItem {
	fr := r.doc.FileRef
	var szPtr *int64
	if r.doc.SourceVersion.SizeKnown {
		sz := r.doc.SourceVersion.SizeBytes
		szPtr = &sz
	}
	var modPtr *time.Time
	if r.doc.SourceVersion.ModTimeUnixNano > 0 {
		mt := time.Unix(0, r.doc.SourceVersion.ModTimeUnixNano)
		modPtr = &mt
	}
	return model.SearchItem{
		ResultID:    "content:" + fr.OpaqueEntryID,
		Provider:    "content",
		Kind:        model.ItemKindContentHit,
		TargetRef:   model.TargetRef{Kind: model.ItemKindContentHit, FileRef: &fr, OpaqueTargetID: fr.OpaqueEntryID},
		DisplayName: r.entry.Name,
		DisplayPath: r.entry.ParentPath,
		NativePath:  fr.CurrentNativePath,
		Type:        r.entry.TypeGroup,
		Extension:   r.entry.Extension,
		SizeBytes:   szPtr,
		ModTime:     modPtr,
		Offline:     fr.IsOffline,
		AvailableActions: []model.ActionKind{
			model.ActionOpen, model.ActionReveal, model.ActionCopyPath,
		},
		MatchInfo: model.MatchInfo{
			Score:            r.score,
			MatchedField:     "content",
			Snippets:         r.snippets,
			ContentStatus:    r.doc.Status,
			ContentTruncated: r.truncated,
		},
	}
}

func osDisplayPath(raw []byte, fallback string) (string, bool) {
	if len(raw) == 0 {
		return fallback, true
	}
	if _, err := os.Stat(fallback); err == nil {
		return fallback, true
	}
	return fallback, true
}
