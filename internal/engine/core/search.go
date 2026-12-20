package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Search executes a filename or content query against the current immutable index generation.
// Guarantees (Spec QRY-001..005, TXT-004..005):
// - Zero-copy streaming evaluation directly over OS mmap'd DZN2 filename shards (allocating SearchItems ONLY for final top-K).
// - Applies ALL Query AST filters BEFORE top-K selection.
// - Stable tie-breaker by deterministic docID / OpaqueEntryID across pages.
// - End-to-end ctx cancellation & deadline enforcement.
// - Stateless TTL-bounded cursor validation (60s TTL; CURSOR_EXPIRED on generation/policy/epoch/sort change).
// - Partial results NEVER emit a NextCursor.
// - Distinguishes zero-match from unconfigured, building, offline, permission-denied, or corrupt sources.
func (e *Engine) Search(ctx context.Context, req model.SearchRequest) model.SearchBatch {
	e.touchActivity()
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

	if !req.Sort.IsValid() {
		baseBatch.Completion = model.CompletionError
		baseBatch.Error = model.NewError(model.ErrInvalidQuery, "invalid sort order")
		return baseBatch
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

	if req.Query.IsEmpty() && req.RawQuery != "" {
		ast, err := query.Parse(req.RawQuery)
		if err != nil {
			baseBatch.Completion = model.CompletionError
			baseBatch.Error = model.NewError(model.ErrInvalidQuery, err.Error())
			return baseBatch
		}
		req.Query = ast
	}
	if req.Scope == model.ScopeContent && !req.Query.IsEmpty() && !req.Query.HasText() {
		baseBatch.Completion = model.CompletionError
		baseBatch.Error = model.NewError(model.ErrInvalidQuery, "content search requires a word or phrase")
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
		req = cur.Resume(req)
	}

	var result model.SearchBatch
	if req.Scope == model.ScopeContent {
		result = e.searchContent(qctx, req, snap, curPolRev, curContentEpoch, offset, baseBatch)
	} else {
		result = e.searchFilenames(qctx, req, snap, curPolRev, offset, baseBatch)
	}
	// Check revocation after ranking and page construction too. Discard
	// counts, cursors and snippets from any superseded policy.
	e.mu.RLock()
	revoked := e.policyRevision != curPolRev || (req.Scope == model.ScopeContent && e.contentEpoch != curContentEpoch)
	e.mu.RUnlock()
	if revoked {
		baseBatch.Completion = model.CompletionPartial
		baseBatch.Coverage.Complete = false
		baseBatch.Coverage.Partial = true
		baseBatch.Count = model.ResultCount{Kind: model.CountUnknown}
		return baseBatch
	}
	return result
}

// scoredDoc is an 8-byte lightweight candidate record kept during scanning/sorting.
// Full SearchItems are allocated ONLY for the final winning page (<= 50 items).
type scoredDoc struct {
	docID uint32
	score float32
}

type preparedQueryAST struct {
	phrases          []string
	terms            []string
	orGroups         [][]string
	hasText          bool
	literal          string
	nameBuf, pathBuf []byte
}

func prepareQueryAST(ast model.QueryAST) preparedQueryAST {
	pq := preparedQueryAST{
		hasText: len(ast.Terms) > 0 || len(ast.Phrases) > 0 || len(ast.OrGroups) > 0,
	}
	if len(ast.Phrases) > 0 {
		pq.phrases = make([]string, len(ast.Phrases))
		for i, p := range ast.Phrases {
			pq.phrases[i] = FoldMatchKey(p)
		}
	}
	if len(ast.Terms) > 0 {
		pq.terms = make([]string, len(ast.Terms))
		for i, t := range ast.Terms {
			pq.terms[i] = FoldMatchKey(t)
		}
	}
	if len(ast.OrGroups) > 0 {
		pq.orGroups = make([][]string, len(ast.OrGroups))
		for i, g := range ast.OrGroups {
			fg := make([]string, len(g))
			for j, alt := range g {
				fg[j] = FoldMatchKey(alt)
			}
			pq.orGroups[i] = fg
		}
	}
	if len(pq.orGroups) == 0 && pq.hasText {
		pq.literal = FoldMatchKey(query.LiteralName(ast))
	}
	return pq
}

func (e *Engine) searchFilenames(
	ctx context.Context,
	req model.SearchRequest,
	snap *Snapshot,
	curPolRev uint64,
	offset int,
	batch model.SearchBatch,
) model.SearchBatch {
	ni := snap.NameIndex
	deltaSnap := e.getDeltaSnapshot(snap.Generation)
	hasBase := ni != nil && ni.Count() > 0
	hasDelta := deltaSnap != nil && len(deltaSnap.Upserts) > 0
	if !hasBase && !hasDelta {
		zero := int64(0)
		batch.Count = model.ResultCount{Matched: &zero, Shown: 0, Kind: model.CountExact}
		return batch
	}

	// Step 1: Narrow base candidate doc IDs via mmap-backed trigram index when possible (cached in 32 MiB LRU).
	var candidates []uint32
	var usedIndex bool
	if hasBase {
		candidates, usedIndex = e.narrowNameCandidates(req, snap)
	}
	pq := prepareQueryAST(req.Query)
	filters := req.Query.Filters
	hasFilters := !filters.IsEmpty()
	pathScratch := make([]byte, 0, 512)

	e.mu.RLock()
	sources := e.searchSourcesLocked()
	globalNameEx := e.globalNameExcludeGlobs
	e.mu.RUnlock()
	// Apply private/paused membership before counting, sorting or slicing
	// the page. A hidden hit must never displace a visible result.
	allowed := make(map[string]bool, len(sources))
	for _, s := range sources {
		if s.NamePolicy.Enabled {
			allowed[s.SourceID] = true
		}
	}
	visible := func(ids []string) bool {
		for _, id := range ids {
			if allowed[id] {
				return true
			}
		}
		return false
	}
	var mask uint32
	var groups []bool
	if ni != nil {
		for i, id := range ni.sources {
			if i < 32 && allowed[id] {
				mask |= 1 << uint(i)
			}
		}
		if ni.sets != nil {
			groups = make([]bool, len(ni.sets))
			for i, set := range ni.sets {
				groups[i] = visible(set)
			}
		}
	}

	// Count every visible hit, but only retain the prefix needed by the
	// cursor. Clamp against the number of candidates before adding offset
	// and limit, so even an out-of-range cursor cannot force an allocation.
	var available int
	if usedIndex {
		available = len(candidates)
	} else if hasBase {
		available = ni.Count()
	}
	if hasDelta {
		available += len(deltaSnap.Upserts)
	}
	// While a policy update is rebuilding the index, an unchanged source
	// ID can have narrower path rules. Evaluate them before the bounded
	// heap so a revoked result cannot consume a slot or affect the count.
	checkPaths := snap.PolicyRevision != curPolRev
	allowedPath := func(path string) bool {
		// Mounts were checked during indexing and are checked again for
		// the winning page. Do not issue a statfs per matching candidate.
		return len(shared.EffectiveNameMembershipForLocalPath(path, sources, globalNameEx, e.protectedPaths)) != 0
	}
	keep := 0
	if offset < available {
		keep = offset + min(available-offset, req.Limit)
	}
	top := topDocs{limit: keep, less: docLess(ni, deltaSnap, req.Sort)}
	evalDoc := func(docID uint32) {
		if deltaSnap != nil && deltaSnap.IsMasked(docID) {
			return
		}
		code := ni.SourceMask(docID)
		if groups == nil {
			if code&mask == 0 {
				return
			}
		} else if uint64(code) >= uint64(len(groups)) || !groups[code] {
			return
		}
		nameView := ni.NameView(docID)
		isDir := ni.IsDir(docID)

		// Apply ALL Query AST filters BEFORE top-K selection (Spec QRY-003, AC-QRY-01) with zero struct alloc!
		if hasFilters {
			if !matchesFiltersZeroAlloc(ni, docID, nameView, isDir, filters, &pathScratch) {
				return
			}
		}

		var pathView string
		if req.IncludePathMatch {
			// An in: filter already reconstructed this path in the same buffer.
			if len(filters.InPaths) == 0 {
				pathScratch = ni.NativePathInto(docID, pathScratch)
			}
			pathView = scratchView(pathScratch)
		}

		ok, score := pq.matchFilename(nameView, pathView, isDir, req.EnableFuzzy)
		if !ok {
			return
		}
		if checkPaths {
			if !req.IncludePathMatch && len(filters.InPaths) == 0 {
				pathScratch = ni.NativePathInto(docID, pathScratch)
			}
			if !allowedPath(scratchView(pathScratch)) {
				return
			}
		}
		top.add(scoredDoc{docID: docID, score: score})
	}

	if hasBase {
		totalDocs := ni.Count()
		if usedIndex {
			for i, docID := range candidates {
				if i&1023 == 0 && ctx.Err() != nil {
					return finishInterruptedBatch(ctx, batch)
				}
				if int(docID) < totalDocs {
					evalDoc(docID)
				}
			}
		} else {
			for i := 0; i < totalDocs; i++ {
				if i&1023 == 0 && ctx.Err() != nil {
					return finishInterruptedBatch(ctx, batch)
				}
				evalDoc(uint32(i))
			}
		}
	}

	// Step 1b: Evaluate lightweight live delta overlay entries (< 4096 items; zero full-shard rebuild).
	if hasDelta {
		for idx, ent := range deltaSnap.Upserts {
			if idx&255 == 0 && ctx.Err() != nil {
				return finishInterruptedBatch(ctx, batch)
			}
			if !visible(ent.FileRef.SourceMemberships) || (hasFilters && !matchesFiltersIndexedEntry(ent, filters)) {
				continue
			}
			var pathView string
			if req.IncludePathMatch {
				pathView = ent.FileRef.CurrentNativePath
			}
			ok, score := pq.matchFilename(ent.Name, pathView, ent.FileRef.IsDir, req.EnableFuzzy)
			if !ok || checkPaths && !allowedPath(ent.FileRef.CurrentNativePath) {
				continue
			}
			top.add(scoredDoc{docID: deltaDocFlag | uint32(idx), score: score})
		}
	}

	if ctx.Err() != nil {
		return finishInterruptedBatch(ctx, batch)
	}

	matches := top.sorted()
	if ctx.Err() != nil {
		return finishInterruptedBatch(ctx, batch)
	}
	totalMatched := int64(top.count)
	if offset >= len(matches) {
		batch.Items = []model.SearchItem{}
		batch.Count = model.ResultCount{Matched: &totalMatched, Shown: 0, Kind: model.CountExact}
		return batch
	}

	// Materialize full SearchItems ONLY for the final winning page (<= 50 items)!
	page := matches[offset:]
	items := make([]model.SearchItem, 0, len(page))
	matScratch := make([]byte, 0, 512)
	for _, m := range page {
		var ent IndexedEntry
		if m.docID&deltaDocFlag != 0 && deltaSnap != nil {
			ent = *deltaSnap.Upserts[m.docID&^deltaDocFlag]
		} else {
			ent = ni.MaterializeEntry(m.docID, matScratch)
		}
		// A policy change can revoke paths while a replacement generation
		// is still building. Validate just this page against the live scopes.
		ent.FileRef.SourceMemberships = EffectiveNameMembership(ent.FileRef.CurrentNativePath, sources, globalNameEx, e.protectedPaths)
		if len(ent.FileRef.SourceMemberships) == 0 {
			continue
		}
		_, _, field, nameHL, pathHL := matchFilenameAST(ent, req.Query, req.IncludePathMatch, req.EnableFuzzy)
		score := float64(m.score)
		items = append(items, entryToSearchItem(scoredEntry{
			entry:        ent,
			score:        score,
			matchedField: field,
			nameHL:       nameHL,
			pathHL:       pathHL,
		}))
	}

	batch.Items = items
	batch.Count = model.ResultCount{Matched: &totalMatched, Shown: len(items), Kind: model.CountExact}
	if len(items) != len(page) {
		batch.Count = model.ResultCount{Kind: model.CountUnknown, Shown: len(items)}
		batch.Coverage.Complete = false
		batch.Coverage.Partial = true
		batch.Completion = model.CompletionPartial
	}
	if end := len(matches); end < top.count && batch.Completion == model.CompletionComplete {
		batch.NextCursor = EncodeCursor(SearchCursor{
			SnapshotGeneration: snap.Generation,
			PolicyRevision:     curPolRev,
			ContentEpoch:       snap.ContentEpoch,
			Offset:             end,
			IssuedAtUnix:       time.Now().Unix(),
		}.Bind(req))
	}
	return batch
}

func matchesFiltersZeroAlloc(
	ni *MappedNameIndex,
	docID uint32,
	nameView string,
	isDir bool,
	f model.QueryFilters,
	pathScratch *[]byte,
) bool {
	if len(f.Kinds) > 0 {
		ok := false
		for _, k := range f.Kinds {
			if (k == model.EntryKindFolder && isDir) || (k == model.EntryKindFile && !isDir) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}

	if len(f.Types) > 0 {
		tg := ni.TypeGroup(docID)
		// Mapped indexes created before the latest extension registry
		// still classify newer document suffixes as "other".
		if tg == model.TypeGroupOther && !isDir {
			tg = query.ClassifyFile(nameView, false).TypeGroup
		}
		ok := false
		for _, want := range f.Types {
			if tg == want {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}

	if len(f.Extensions) > 0 {
		if isDir {
			return false
		}
		ok := false
		for _, ext := range f.Extensions {
			if query.MatchExtension(nameView, false, ext) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}

	if len(f.Sizes) > 0 {
		// Folders MUST NOT match size filters as 0-byte files (Spec QRY-002).
		if isDir || !ni.SizeKnown(docID) {
			return false
		}
		sz := ni.SizeBytes(docID)
		ok := false
		for _, sf := range f.Sizes {
			m := true
			if sf.MinBytes != nil {
				if sf.MinExclusive {
					m = m && sz > *sf.MinBytes
				} else {
					m = m && sz >= *sf.MinBytes
				}
			}
			if sf.MaxBytes != nil {
				if sf.MaxExclusive {
					m = m && sz < *sf.MaxBytes
				} else {
					m = m && sz <= *sf.MaxBytes
				}
			}
			if m {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}

	if len(f.Modified) > 0 {
		ns := ni.ModTimeUnixNano(docID)
		if ns <= 0 {
			return false
		}
		mt := time.Unix(0, ns)
		ok := false
		for _, tf := range f.Modified {
			m := true
			if tf.After != nil {
				m = m && !mt.Before(*tf.After)
			}
			if tf.Before != nil {
				m = m && mt.Before(*tf.Before)
			}
			if m {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}

	if len(f.InPaths) > 0 {
		pb := ni.NativePathInto(docID, *pathScratch)
		*pathScratch = pb
		nativePath := scratchView(pb)
		fc := query.FilterCandidate{
			Name:          nameView,
			NativePath:    nativePath,
			IsDir:         isDir,
			CaseSensitive: ni.CaseSensitive(docID),
		}
		if !query.MatchesFilters(fc, model.QueryFilters{InPaths: f.InPaths}) {
			return false
		}
	}

	return true
}

// scratchView is valid only until the caller reuses the per-query buffer.
// Search results and retained heap entries must never reference its contents.
func scratchView(buf []byte) string {
	return unsafe.String(unsafe.SliceData(buf), len(buf))
}

func (pq *preparedQueryAST) matchFilename(nameView, pathView string, isDir, enableFuzzy bool) (bool, float32) {
	if !pq.hasText {
		return true, 1.0
	}

	// Fold each name once for all terms, exact/stem bonuses and fuzzy
	// matching. Fold a path only after a term actually misses the name.
	pq.nameBuf = foldNameInto(nameView, pq.nameBuf)
	nameView = scratchView(pq.nameBuf)
	pathFolded := false
	var score float32
	weakest := float32(115)
	matchOne := func(foldedNeedle string, isPhrase bool) (bool, float32) {
		if idx := strings.Index(nameView, foldedNeedle); idx >= 0 {
			var bonus float32 = 10.0
			if nameView == foldedNeedle {
				bonus = 100.0
			} else if idx == 0 && !isDir && strings.TrimSuffix(nameView, filepath.Ext(nameView)) == foldedNeedle {
				bonus = 80.0
			} else if idx == 0 {
				bonus = 50.0
			}
			if isPhrase {
				bonus += 15.0
			}
			return true, bonus
		}
		if pathView != "" {
			if !pathFolded {
				pq.pathBuf = foldNameInto(pathView, pq.pathBuf)
				pathView = scratchView(pq.pathBuf)
				pathFolded = true
			}
			if strings.Contains(pathView, foldedNeedle) {
				return true, 3.0
			}
		}
		if enableFuzzy && !isPhrase {
			if ok, fscore := fuzzySubsequenceMatch(nameView, foldedNeedle); ok {
				return true, float32(fscore)
			}
		}
		return false, 0
	}

	for _, p := range pq.phrases {
		ok, s := matchOne(p, true)
		if !ok {
			return false, 0
		}
		weakest = min(weakest, s)
		score += s
	}
	for _, t := range pq.terms {
		ok, s := matchOne(t, false)
		if !ok {
			return false, 0
		}
		weakest = min(weakest, s)
		score += s
	}
	for _, grp := range pq.orGroups {
		var best float32
		grpOK := false
		for _, alt := range grp {
			if ok, s := matchOne(alt, false); ok {
				grpOK = true
				if s > best {
					best = s
				}
			}
		}
		if !grpOK {
			return false, 0
		}
		weakest = min(weakest, best)
		score += best
	}
	// One path-only or fuzzy clause must not inherit the score of a
	// different clause that happens to equal the whole basename.
	if weakest <= 3 {
		return true, weakest
	}
	// A full basename, an exact stem and a literal multi-word prefix
	// take precedence over matches on individual words. Never strip a
	// directory's suffix: a folder named "notes.old" isn't a notes file.
	if pq.literal != "" {
		switch {
		case nameView == pq.literal:
			return true, 100
		case !isDir && strings.TrimSuffix(nameView, filepath.Ext(nameView)) == pq.literal:
			return true, 90
		case len(pq.terms)+len(pq.phrases) > 1:
			if pos := strings.Index(nameView, pq.literal); pos >= 0 {
				if pos == 0 {
					return true, 75
				}
				return true, 55
			}
			// A repeated term can match one occurrence several times.
			// Bound split-word scores below a contiguous literal match.
			return true, min(35, score/float32(len(pq.terms)+len(pq.phrases)))
		}
	}
	return true, score / float32(len(pq.terms)+len(pq.phrases)+len(pq.orGroups))
}

func matchesFiltersIndexedEntry(ent *IndexedEntry, f model.QueryFilters) bool {
	if ent == nil {
		return false
	}
	var sizePtr *int64
	if !ent.FileRef.IsDir && ent.FileRef.FileVersion.SizeKnown {
		sz := ent.FileRef.FileVersion.SizeBytes
		sizePtr = &sz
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
		SizeBytes:     sizePtr,
		ModTime:       modPtr,
		CaseSensitive: ent.CaseSensitive,
	}
	return query.MatchesFilters(fc, f)
}

func docLess(ni *MappedNameIndex, delta *DeltaSnapshot, order model.SortOrder) func(a, b scoredDoc) bool {
	hasDelta := delta != nil && len(delta.Upserts) > 0
	getName := func(docID uint32) string {
		if hasDelta && docID&deltaDocFlag != 0 {
			return delta.Upserts[docID&^deltaDocFlag].Name
		}
		return ni.NameView(docID)
	}
	getModTime := func(docID uint32) int64 {
		if hasDelta && docID&deltaDocFlag != 0 {
			return delta.Upserts[docID&^deltaDocFlag].FileRef.FileVersion.ModTimeUnixNano
		}
		return ni.ModTimeUnixNano(docID)
	}
	getSizeKnown := func(docID uint32) bool {
		if hasDelta && docID&deltaDocFlag != 0 {
			ent := delta.Upserts[docID&^deltaDocFlag]
			return !ent.FileRef.IsDir && ent.FileRef.FileVersion.SizeKnown
		}
		return !ni.IsDir(docID) && ni.SizeKnown(docID)
	}
	getSize := func(docID uint32) int64 {
		if hasDelta && docID&deltaDocFlag != 0 {
			return delta.Upserts[docID&^deltaDocFlag].FileRef.FileVersion.SizeBytes
		}
		return ni.SizeBytes(docID)
	}
	getNameLen := func(docID uint32) int {
		if hasDelta && docID&deltaDocFlag != 0 {
			return len(delta.Upserts[docID&^deltaDocFlag].Name)
		}
		return len(ni.NameBytes(docID))
	}

	return func(a, b scoredDoc) bool {
		switch order {
		case model.SortNameAsc:
			if c := compareFoldZeroAlloc(getName(a.docID), getName(b.docID)); c != 0 {
				return c < 0
			}
		case model.SortNameDesc:
			if c := compareFoldZeroAlloc(getName(a.docID), getName(b.docID)); c != 0 {
				return c > 0
			}
		case model.SortModifiedDesc:
			am, bm := getModTime(a.docID), getModTime(b.docID)
			if (am == 0) != (bm == 0) {
				return am != 0
			}
			if am != bm {
				return am > bm
			}
		case model.SortModifiedAsc:
			am, bm := getModTime(a.docID), getModTime(b.docID)
			if (am == 0) != (bm == 0) {
				return am != 0
			}
			if am != bm {
				return am < bm
			}
		case model.SortSizeDesc:
			aKnown, bKnown := getSizeKnown(a.docID), getSizeKnown(b.docID)
			if aKnown != bKnown {
				return aKnown
			}
			if aKnown {
				as, bs := getSize(a.docID), getSize(b.docID)
				if as != bs {
					return as > bs
				}
			}
		case model.SortSizeAsc:
			aKnown, bKnown := getSizeKnown(a.docID), getSizeKnown(b.docID)
			if aKnown != bKnown {
				return aKnown
			}
			if aKnown {
				as, bs := getSize(a.docID), getSize(b.docID)
				if as != bs {
					return as < bs
				}
			}
		default: // SortRelevance
			if a.score != b.score {
				return a.score > b.score
			}
			al, bl := getNameLen(a.docID), getNameLen(b.docID)
			if al != bl {
				return al < bl
			}
		}
		// Stable deterministic tie-breaker (DZN2 docIDs and delta Upserts are both sorted by NativePath).
		return a.docID < b.docID
	}
}

// topDocs keeps the worst retained document at the root of a max heap.
// The first page of a broad search needs O(limit) memory, even when every
// name matches. Narrow queries avoid heap work altogether.
type topDocs struct {
	items        []scoredDoc
	less         func(a, b scoredDoc) bool
	count, limit int
}

func (t *topDocs) add(doc scoredDoc) {
	t.count++
	if t.limit == 0 {
		return
	}
	if len(t.items) < t.limit {
		t.items = append(t.items, doc)
		return
	}
	if t.count == t.limit+1 {
		for i := len(t.items)/2 - 1; i >= 0; i-- {
			t.down(i)
		}
	}
	if t.less(doc, t.items[0]) {
		t.items[0] = doc
		t.down(0)
	}
}

func (t *topDocs) down(i int) {
	for {
		child := 2*i + 1
		if child >= len(t.items) {
			return
		}
		if child+1 < len(t.items) && t.less(t.items[child], t.items[child+1]) {
			child++
		}
		if !t.less(t.items[i], t.items[child]) {
			return
		}
		t.items[i], t.items[child] = t.items[child], t.items[i]
		i = child
	}
}

func (t *topDocs) sorted() []scoredDoc {
	sort.Slice(t.items, func(i, j int) bool { return t.less(t.items[i], t.items[j]) })
	return t.items
}

type scoredEntry struct {
	entry        IndexedEntry
	score        float64
	matchedField string
	nameHL       []model.TextRange
	pathHL       []model.TextRange
}

func (e *Engine) narrowNameCandidates(req model.SearchRequest, snap *Snapshot) ([]uint32, bool) {
	if snap.NameTrigrams == nil || req.IncludePathMatch || req.EnableFuzzy {
		return nil, false
	}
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
	if len(cur)*4 < cap(cur) {
		cur = append([]uint32(nil), cur...)
	}
	e.nameQueryCache.Put(cacheKey, cur, int64(cap(cur)*4+len(cacheKey)+64))
	return cur, true
}

type scoredContent struct {
	doc       *model.ContentDocument
	name      string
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

	var candidateDocIDs []uint32
	shortQueryFallback := false
	usedTrigram := false

	if snap.ContentTrigrams != nil && len(needles) > 0 {
		var indexed []string
		for _, n := range needles {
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

	candidateCount := len(candidateDocIDs)
	if !usedTrigram {
		shortQueryFallback = true
		candidateCount = len(snap.ContentDocs)
	}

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
	allSources := e.searchSourcesLocked()
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	e.mu.RUnlock()

	queryHash := ComputeQueryHash(req)
	for i := 0; i < candidateCount; i++ {
		docID := uint32(i)
		if usedTrigram {
			docID = candidateDocIDs[i]
		}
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
		// The snapshot remains pinned through sorting and materialization.
		doc := &snap.ContentDocs[docID].Document

		if doc.Status != model.ContentStatusIndexed && doc.Status != model.ContentStatusTruncated {
			continue
		}

		cm := EffectiveContentScope(doc.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
		if !documentCurrent(doc, cm, curContentEpoch) {
			continue
		}

		name := filepath.Base(doc.FileRef.CurrentNativePath)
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
			Name:          name,
			NativePath:    doc.FileRef.CurrentNativePath,
			IsDir:         false,
			CaseSensitive: cm.Source.FilesystemIdentity.CaseSensitive,
			SizeBytes:     szPtr,
			ModTime:       modPtr,
		}
		if !query.MatchesFilters(fc, req.Query.Filters) {
			continue
		}

		if checkedCandidates >= maxCandidates || rawReadBytes >= maxRaw || extractedBytes >= maxExtracted {
			budgetHit = true
			break
		}
		checkedCandidates++

		// Extract performs one handle-bound read with pre/post identity,
		// scope and fingerprint checks. Never re-open a just-verified path.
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
		if ctx.Err() != nil {
			if ctx.Err() == context.Canceled {
				return finishInterruptedBatch(ctx, batch)
			}
			deadlineHit = true
			break
		}
		if out != nil {
			rawReadBytes += max(out.IndexedBytes, out.Version.CoveredBytes)
			extractedBytes += int64(len(out.Text))
		}
		// Transient read failures leave the published version unverified.
		// Only a successful read of a different version warrants a repair.
		if exErr != nil || out == nil || out.Version.Fingerprint == "" {
			continue
		}
		if !sameContentVersion(doc, out) {
			if e.markContentDocStale(doc) {
				e.queueDocument(ctx, documentTask(doc.FileRef, cm, curPolRev, curContentEpoch))
			}
			continue
		}
		if out.Status != model.ContentStatusIndexed && out.Status != model.ContentStatusTruncated {
			continue
		}

		matched, score := matchContentTextAST(FoldMatchKey(out.Text), req.Query)
		if !matched {
			continue
		}

		snipKey := doc.FileRef.OpaqueEntryID + ":" + doc.SourceVersion.Fingerprint + ":" + queryHash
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
			name:      name,
			score:     score,
			snippets:  snips,
			truncated: doc.Coverage.Truncated || out.Truncated,
		})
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
		if !isPartial && end < len(results) {
			batch.NextCursor = EncodeCursor(SearchCursor{
				SnapshotGeneration: snap.Generation,
				PolicyRevision:     curPolRev,
				ContentEpoch:       curContentEpoch,
				Offset:             end,
				IssuedAtUnix:       time.Now().Unix(),
			}.Bind(req))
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

// A background extraction may have replaced the document during a slow
// verification. Never invalidate that replacement using the old snapshot.
func (e *Engine) markContentDocStale(expected *model.ContentDocument) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	doc := e.contentDocs[expected.FileRef.OpaqueEntryID]
	if doc == nil || doc.Generation != expected.Generation ||
		doc.SourceIncarnation != expected.SourceIncarnation || doc.ContentEpoch != expected.ContentEpoch ||
		doc.PolicyRevision != expected.PolicyRevision || doc.SourceVersion != expected.SourceVersion ||
		doc.SourceDeviceID != expected.SourceDeviceID || doc.SourceFileID != expected.SourceFileID ||
		doc.FileRef.CurrentNativePath != expected.FileRef.CurrentNativePath {
		return false
	}
	e.markContentDocStaleLocked(doc)
	// A previous repair may have timed out before it reached the queue.
	// The queue coalesces concurrent retries by entry ID.
	return true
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
		case model.SourceStateReady:
			if scope == model.ScopeContent && (sr.contentAwaitingPublish || sr.status.Counts.PendingExtract > 0 || sr.status.Stage == model.IndexStageExtracting) {
				cov.Complete = false
				cov.Building = true
				cov.BuildingSources = append(cov.BuildingSources, id)
			}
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
	// Keep even a long near-contiguous fuzzy match below literal
	// substring and path hits (3 points). Raw consecutive runs grow O(n²).
	return true, 3 - 3/(1+score)
}

func sortScoredContent(items []scoredContent, order model.SortOrder) {
	sort.Slice(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		switch order {
		case model.SortSizeAsc, model.SortSizeDesc:
			if a.doc.SourceVersion.SizeKnown != b.doc.SourceVersion.SizeKnown {
				return a.doc.SourceVersion.SizeKnown
			}
		case model.SortModifiedAsc, model.SortModifiedDesc:
			if (a.doc.SourceVersion.ModTimeUnixNano == 0) != (b.doc.SourceVersion.ModTimeUnixNano == 0) {
				return a.doc.SourceVersion.ModTimeUnixNano != 0
			}
		}
		switch order {
		case model.SortNameAsc:
			if c := compareFoldZeroAlloc(a.name, b.name); c != 0 {
				return c < 0
			}
		case model.SortNameDesc:
			if c := compareFoldZeroAlloc(a.name, b.name); c != 0 {
				return c > 0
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
		ResultID:         "file:" + fr.OpaqueEntryID,
		Provider:         "files",
		Kind:             kind,
		TargetRef:        model.TargetRef{Kind: kind, FileRef: &fr, OpaqueTargetID: fr.OpaqueEntryID},
		DisplayName:      ent.Name,
		DisplayPath:      dispPath,
		NativePath:       fr.CurrentNativePath,
		Type:             ent.TypeGroup,
		Extension:        ent.Extension,
		SizeBytes:        szPtr,
		ModTime:          modPtr,
		Offline:          fr.IsOffline,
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
	cls := query.ClassifyFile(r.name, false)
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
		DisplayName: r.name,
		DisplayPath: filepath.Dir(fr.CurrentNativePath),
		NativePath:  fr.CurrentNativePath,
		Type:        cls.TypeGroup,
		Extension:   cls.CompoundExt,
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
