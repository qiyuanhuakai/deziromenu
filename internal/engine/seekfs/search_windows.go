package seekfs

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Only emit operators from the parsed query. A literal user term such as
// "content:abc" in filename mode must not switch on document searches.
func serviceQuery(q model.QueryAST, content bool, order model.SortOrder) (string, error) {
	var parts []string
	literal := func(s string, phrase bool) (string, error) {
		if s == "" || strings.ContainsAny(s, "\"\x00\r\n|") {
			return "", errors.New("invalid literal in seekfs query")
		}
		if phrase || strings.ContainsAny(s, " \t:!~^$'*?[]{}") || strings.HasPrefix(s, "-") {
			s = "\"" + s + "\""
		}
		if content {
			return "content:" + s, nil
		}
		return s, nil
	}
	for _, s := range q.Terms {
		token, err := literal(s, false)
		if err != nil {
			return "", err
		}
		parts = append(parts, token)
	}
	for _, s := range q.Phrases {
		token, err := literal(s, true)
		if err != nil {
			return "", err
		}
		parts = append(parts, token)
	}
	for _, group := range q.OrGroups {
		var alternatives []string
		for _, s := range group {
			token, err := literal(s, false)
			if err != nil {
				return "", err
			}
			alternatives = append(alternatives, token)
		}
		if len(alternatives) > 0 {
			parts = append(parts, strings.Join(alternatives, "|"))
		}
	}
	if content && len(parts) == 0 {
		return "", errors.New("content search requires a word or phrase")
	}
	f := q.Filters
	if len(f.Kinds) == 1 {
		switch f.Kinds[0] {
		case model.EntryKindFolder:
			parts = append(parts, "type:dir")
		case model.EntryKindFile:
			parts = append(parts, "type:file")
		}
	}
	extensions := f.Extensions
	if len(extensions) == 0 {
		extensions = query.CandidateExtensions(f.Types)
		if len(f.Types) == 1 && f.Types[0] == model.TypeGroupFolder && len(f.Kinds) == 0 {
			parts = append(parts, "type:dir")
		}
	}
	if len(extensions) > 0 {
		var exts []string
		for _, x := range extensions {
			x = strings.TrimPrefix(x, ".")
			if x == "" || strings.ContainsAny(x, " \t\n\r|:\"\\/*?") {
				return "", errors.New("invalid extension")
			}
			// SeekFS uses the last extension. Recheck compound suffixes locally.
			if i := strings.LastIndexByte(x, '.'); i >= 0 {
				x = x[i+1:]
			}
			if !slices.Contains(exts, "ext:"+x) {
				exts = append(exts, "ext:"+x)
			}
		}
		parts = append(parts, strings.Join(exts, "|"))
	}
	// SeekFS accepts lower date bounds in UTC calendar days. Round
	// down and recheck the exact local time and exclusive end in item().
	if len(f.Modified) == 1 && f.Modified[0].After != nil {
		parts = append(parts, "dm:"+f.Modified[0].After.UTC().Format("2006-01-02"))
	}
	if len(f.Sizes) == 1 {
		sz := f.Sizes[0]
		if sz.MinBytes != nil {
			op := ">="
			if sz.MinExclusive {
				op = ">"
			}
			parts = append(parts, "size:"+op+strconv.FormatInt(*sz.MinBytes, 10))
		}
		if sz.MaxBytes != nil {
			op := "<="
			if sz.MaxExclusive {
				op = "<"
			}
			parts = append(parts, "size:"+op+strconv.FormatInt(*sz.MaxBytes, 10))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "type:file|type:dir")
	}
	switch order {
	case "", model.SortRelevance:
		if content {
			parts = append(parts, "sort:relevance")
		}
	case model.SortModifiedDesc:
		parts = append(parts, "sort:modified")
	case model.SortSizeAsc:
		parts = append(parts, "sort:size")
	}
	return strings.Join(parts, " "), nil
}

func matchesFormat(policy model.ContentPolicy, path string) bool {
	if len(policy.FormatGroups) == 0 {
		return true
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	for group, exts := range richFormats {
		if slices.Contains(exts, ext) {
			return slices.Contains(policy.FormatGroups, group)
		}
	}
	return slices.Contains(policy.FormatGroups, "text")
}

// Keep only fields required for ranking and page materialization. Scope,
// filter and access checks still precede deduplication and pagination.
type searchCandidate struct {
	path, name, sourceID, snippet          string
	sortName                               string
	modified                               *time.Time
	size                                   *int64
	score                                  float64
	highlight                              model.TextRange
	isDir, caseSensitive, pathMatch, stale bool
}

func (r route) candidate(row serviceRow, src model.Source, cfg configuration, protected []string, filters model.QueryFilters, rank int, access directoryAccess) (searchCandidate, bool) {
	var it searchCandidate
	if !filepath.IsAbs(row.Path) || strings.ContainsRune(row.Path, 0) {
		return it, false
	}
	path := filepath.Clean(row.Path)
	cs := src.FilesystemIdentity.CaseSensitive
	if !platform.PathUnderRoot(path, r.root, cs) {
		return it, false
	}
	name := filepath.Base(path)
	if row.IsDir {
		row.Size = nil
	}
	var modified *time.Time
	if row.Modified != "" {
		if t, err := time.Parse(time.RFC3339Nano, row.Modified); err == nil {
			modified = &t
		}
	}
	if !query.MatchesFilters(query.FilterCandidate{Name: name, NativePath: path, IsDir: row.IsDir, CaseSensitive: cs, SizeBytes: row.Size, ModTime: modified}, filters) {
		return it, false
	}
	if r.content {
		if row.IsDir || !matchesFormat(src.ContentPolicy, path) {
			return it, false
		}
		cm := shared.EffectiveContentScope(path, cfg.Sources, cfg.Content, protected)
		if !cm.Eligible || cm.Source.SourceID != src.SourceID {
			return it, false
		}
	} else if len(shared.EffectiveNameMembership(path, []model.Source{src}, cfg.Names, protected)) == 0 {
		return it, false
	}
	if r.elevated && !access.visible(path) {
		return it, false
	}
	return searchCandidate{path: path, name: name, sourceID: src.SourceID, snippet: row.Snippet, modified: modified,
		size: row.Size, score: 100 / float64(rank+1), isDir: row.IsDir, caseSensitive: cs}, true
}

// The domain and provider are constant within one request. Use the same
// path equivalence as ComputeOpaqueEntryID, hashing only the returned page.
func (c *searchCandidate) key() string {
	if !c.caseSensitive && utf8.ValidString(c.path) {
		return strings.ToLower(c.path)
	}
	return c.path
}

func (c *searchCandidate) item(content bool) model.SearchItem {
	path, name, cs, modified := c.path, c.name, c.caseSensitive, c.modified
	id := platform.ComputeOpaqueEntryID("seekfs", []byte(path), cs)
	fr := &model.FileRef{IndexDomainID: "seekfs", OpaqueEntryID: id, OpaqueObjectID: id, SourceMemberships: []string{c.sourceID}, CurrentNativePath: path, IsDir: c.isDir}
	if c.size != nil {
		fr.FileVersion.SizeBytes = *c.size
		fr.FileVersion.SizeKnown = true
	}
	if modified != nil {
		fr.FileVersion.ModTimeUnixNano = modified.UnixNano()
	}
	kind, provider, prefix, field := model.ItemKindFile, "files", "file:", "name"
	actions := make([]model.ActionKind, 0, 4)
	actions = append(actions, model.ActionOpen, model.ActionReveal, model.ActionCopyPath)
	if content {
		kind, provider, prefix, field = model.ItemKindContentHit, "content", "content:", "content"
	} else if c.isDir {
		kind = model.ItemKindFolder
	} else {
		actions = append(actions, model.ActionAddToLauncher)
	}
	fc := query.ClassifyFile(name, c.isDir)
	it := model.SearchItem{ResultID: prefix + id, Provider: provider, Kind: kind, TargetRef: model.TargetRef{Kind: kind, FileRef: fr, OpaqueTargetID: id}, DisplayName: name, DisplayPath: filepath.Dir(path), NativePath: path, Type: fc.TypeGroup, Extension: fc.LastExt,
		SizeBytes: c.size, ModTime: modified, AvailableActions: actions, MatchInfo: model.MatchInfo{Score: c.score, MatchedField: field, ContentStale: c.stale}}
	if content {
		it.MatchInfo.ContentStatus = model.ContentStatusIndexed
		if c.snippet != "" {
			sn := model.Snippet{Text: c.snippet}
			n := 0
			for i := range c.snippet {
				if n == 240 {
					sn.Text = strings.Clone(c.snippet[:i])
					sn.Truncated = true
					break
				}
				n++
			}
			it.MatchInfo.Snippets = []model.Snippet{sn}
		}
	} else if c.pathMatch {
		it.MatchInfo.MatchedField = "path"
	} else if c.highlight.End > c.highlight.Start {
		it.MatchInfo.NameHighlights = []model.TextRange{c.highlight}
	}
	return it
}

func compareItems(a, b *searchCandidate, order model.SortOrder) int {
	var n int
	switch order {
	case model.SortNameAsc, model.SortNameDesc:
		n = cmp.Compare(a.sortName, b.sortName)
	case model.SortModifiedAsc, model.SortModifiedDesc:
		if a.modified == nil && b.modified == nil {
			break
		}
		if a.modified == nil || b.modified == nil {
			return missing(a.modified == nil, b.modified == nil)
		}
		n = a.modified.Compare(*b.modified)
	case model.SortSizeAsc, model.SortSizeDesc:
		if a.size == nil && b.size == nil {
			break
		}
		if a.size == nil || b.size == nil {
			return missing(a.size == nil, b.size == nil)
		}
		n = cmp.Compare(*a.size, *b.size)
	default:
		n = cmp.Compare(b.score, a.score)
	}
	switch order {
	case model.SortNameDesc, model.SortSizeDesc, model.SortModifiedDesc:
		n = -n
	}
	// Native name and metadata orders are prefixes of a larger service stream.
	// A path tie-break can move new, same-size or same-time rows ahead of
	// earlier pages. Preserve their ordinal within each stream instead.
	if n == 0 && order != "" && order != model.SortRelevance {
		n = cmp.Compare(b.score, a.score)
	}
	if n == 0 {
		return strings.Compare(a.path, b.path)
	}
	return n
}
func missing(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return 1
	}
	return -1
}

const candidateBudget = 10000

// The Windows bridge includes cache attachment in the first content
// request. Allow the full service deadline, while honoring shorter
// caller deadlines and immediate cancellation on the next keystroke.
const maxSeekDeadlineMS = 30000

func (e *Engine) Search(parent context.Context, req model.SearchRequest) model.SearchBatch {
	content := req.Scope == model.ScopeContent
	if req.Sort == "" {
		req.Sort = model.SortRelevance
	}
	if !req.Sort.IsValid() {
		return model.SearchBatch{RequestID: req.RequestID, QuerySequence: req.QuerySequence, Completion: model.CompletionError, Error: model.NewError(model.ErrInvalidQuery, "invalid sort order")}
	}
	if req.DeadlineMS <= 0 {
		limits := model.DefaultResourceLimits()
		req.DeadlineMS = limits.FileQueryDeadlineMS
		if content {
			req.DeadlineMS = maxSeekDeadlineMS
		}
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(min(req.DeadlineMS, maxSeekDeadlineMS))*time.Millisecond)
	defer cancel()
	// Opening an empty search panel and canceling a stale request
	// must not restart journal replay or load the document store.
	if ctx.Err() != nil {
		completion := model.CompletionCancelled
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			completion = model.CompletionDeadlineExceeded
		}
		return model.SearchBatch{RequestID: req.RequestID, QuerySequence: req.QuerySequence, Completion: completion}
	}
	var wait chan struct{}
	if !req.Query.IsEmpty() || strings.TrimSpace(req.RawQuery) != "" {
		e.mu.Lock()
		e.beginSearchLocked(req.Background, content)
		if e.parked || content && e.contentSleeping {
			e.parked = false
			if content {
				e.contentSleeping = false
			}
			if e.resuming == nil {
				e.resuming = make(chan struct{})
			}
			e.notifyLocked()
		}
		wait = e.resuming
		e.mu.Unlock()
		defer e.finishSearch()
	}
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			completion := model.CompletionCancelled
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				completion = model.CompletionDeadlineExceeded
			}
			return model.SearchBatch{RequestID: req.RequestID, QuerySequence: req.QuerySequence, Completion: completion}
		case <-e.ctx.Done():
			return model.SearchBatch{RequestID: req.RequestID, QuerySequence: req.QuerySequence, Completion: model.CompletionCancelled}
		}
	}
	e.mu.RLock()
	cfg, routes, gen := e.cfg, e.routes, e.generation
	stats := e.statusesLocked("")
	e.mu.RUnlock()
	b := model.SearchBatch{RequestID: req.RequestID, QuerySequence: req.QuerySequence, Provider: "files", SnapshotGeneration: gen, EffectivePolicyRevision: cfg.Revision, ContentEpoch: cfg.Epoch, Items: []model.SearchItem{}, Completion: model.CompletionComplete, Coverage: model.Coverage{State: model.CoverageComplete, Complete: true}, Count: model.ResultCount{Kind: model.CountUnknown}}
	if content {
		b.Provider = "content"
	}
	fail := func(err *model.AppError) model.SearchBatch {
		b.Error = err
		b.Completion = model.CompletionError
		b.Coverage.Complete = false
		b.Items = nil
		b.NextCursor = ""
		return b
	}
	if len(cfg.Sources) == 0 || content && !slices.ContainsFunc(cfg.Sources, func(s model.Source) bool { return s.ContentPolicy.Enabled }) {
		b.Coverage = model.Coverage{State: model.CoverageUnconfigured}
		if content {
			return fail(model.NewError(model.ErrContentNotConfigured, "choose a content directory first"))
		}
		return b
	}
	if req.Limit <= 0 {
		req.Limit = protocol.DefaultBatchLimit
	}
	req.Limit = min(req.Limit, protocol.MaxBatchLimit)
	if req.Query.IsEmpty() && req.RawQuery != "" {
		ast, err := query.Parse(req.RawQuery)
		if err != nil {
			return fail(model.NewError(model.ErrInvalidQuery, err.Error()))
		}
		req.Query = ast
	}
	if req.Query.IsEmpty() {
		zero := int64(0)
		b.Count = model.ResultCount{Kind: model.CountExact, Matched: &zero}
		return b
	}
	offset := 0
	if req.Cursor != "" {
		cur, appErr := shared.DecodeAndValidateCursor(req.Cursor, req, gen, cfg.Revision, cfg.Epoch, time.Minute, time.Now())
		if appErr != nil {
			return fail(appErr)
		}
		if cur.Offset >= candidateBudget {
			return fail(model.NewError(model.ErrCursorExpired, "refine the search to see more matches"))
		}
		offset = cur.Offset
		req = cur.Resume(req)
	}
	q, err := serviceQuery(req.Query, content, req.Sort)
	if err != nil {
		return fail(model.NewError(model.ErrInvalidQuery, err.Error()))
	}
	end := min(offset+req.Limit, candidateBudget)
	access := make(directoryAccess)
	// Paused sources must not win the most-specific content rule.
	visible := cfg
	if content && len(cfg.Paused) > 0 {
		visible.Sources = slices.DeleteFunc(slices.Clone(cfg.Sources), func(s model.Source) bool { return cfg.Paused[s.SourceID] })
	}
	seen := make(map[string]int)
	var items []searchCandidate
	more, partial, capped := false, false, false
	for i, s := range cfg.Sources {
		if !active(s, cfg) || content && !s.ContentPolicy.Enabled || !content && !s.NamePolicy.Enabled {
			continue
		}
		st := stats[i]
		if content && st.ContentError != "" {
			b.Coverage.Complete = false
			b.Coverage.Partial = true
			b.Coverage.State = model.CoveragePartialSourceError
			b.Coverage.Hint = st.ContentError
		} else if st.Coverage.Building || content && (st.Counts.PendingExtract > 0 || st.Stage == model.IndexStageLoadingContent) {
			b.Coverage.Complete = false
			b.Coverage.Building = true
			b.Coverage.State = model.CoverageBuilding
			b.Coverage.BuildingSources = append(b.Coverage.BuildingSources, s.SourceID)
		} else if st.Coverage.Partial {
			b.Coverage.Complete = false
			b.Coverage.Partial = true
			b.Coverage.State = model.CoveragePartialSourceError
			b.Coverage.Hint = st.Coverage.Hint
		}
	}
	deadline, _ := ctx.Deadline()
	// The upstream service has no filename relevance order. Its content
	// relevance and two metadata orders are available natively.
	var names nameRanking
	if !content && (req.Sort == "" || req.Sort == model.SortRelevance) {
		names = rankNames(req.Query)
	}
	// Narrow result sets fit in a single response. Only request a reverse
	// disk-order walk for larger sets. Fuzzy top-ups and content hits do
	// not form one monotone stream in those orders.
	reverse := req.Sort == model.SortNameDesc || req.Sort == model.SortModifiedAsc || req.Sort == model.SortSizeDesc
	canReverse := reverse && !content && !req.EnableFuzzy
	folderOnly := len(req.Query.Filters.Kinds) == 1 && req.Query.Filters.Kinds[0] == model.EntryKindFolder ||
		len(req.Query.Filters.Types) == 1 && req.Query.Filters.Types[0] == model.TypeGroupFolder
	for _, r := range routes {
		if r.content != content {
			continue
		}
		i := cfg.index(r.sourceID)
		if i < 0 || !active(cfg.Sources[i], cfg) {
			continue
		}
		src := cfg.Sources[i]
		localOrder := reverse || req.Sort == model.SortNameAsc && (content || req.EnableFuzzy)
		in := request{Command: "search", Query: q, Under: r.root, Limit: min(500, max(64, end+1)), MatchPath: req.IncludePathMatch && !content, Fuzzy: req.EnableFuzzy && !content, DeadlineUnix: deadline.UnixNano()}
		if len(names.clauses) != 0 || canReverse {
			in.Limit = nameWindow
		} else if localOrder {
			in.Limit = 500
		} else if content {
			// Each potential hit can require reading and parsing a document.
			// Request one extra hit for pagination, then follow the service
			// cursor if local filtering leaves too few visible results.
			in.Limit = min(500, max(8, end+1))
		}
		if len(req.Query.Filters.InPaths) == 1 {
			dir := req.Query.Filters.InPaths[0]
			if platform.PathUnderRoot(dir, r.root, false) {
				in.Under = dir
			} else if !platform.PathUnderRoot(r.root, dir, false) {
				continue
			}
		}
		accepted, ordered, window := 0, 0, 0
		lastOrdered := -1
		for ctx.Err() == nil {
			if b.Coverage.CheckedCandidates >= candidateBudget {
				capped = true
				b.Coverage.BudgetExhausted = true
				if !localOrder {
					partial = true
				}
				break
			}
			in.Limit = min(in.Limit, candidateBudget-b.Coverage.CheckedCandidates)
			in.ClientTimeoutMS = max(1, int(time.Until(deadline).Milliseconds()))
			in.BudgetMS = in.ClientTimeoutMS
			resp, err := r.ep.call(ctx, in)
			if err != nil {
				partial = true
				b.Coverage.FailedSources = append(b.Coverage.FailedSources, r.sourceID)
				b.Coverage.Hint = err.Error()
				break
			}
			if resp.CursorRestarted || in.MenuOrder != resp.MenuOrder {
				return fail(model.NewError(model.ErrCursorExpired, "seekfs index or ordering changed during search"))
			}
			if canReverse && in.Cursor == "" && resp.NextCursor != "" && !resp.BudgetExceeded && ctx.Err() == nil {
				// A service that cannot walk the requested rank table leaves
				// MenuOrder empty. In that case keep its original stream and
				// use the same bounded sort as with older service versions.
				sorted := in
				sorted.MenuOrder = string(req.Sort)
				sorted.Limit = min(500, max(nameWindow, end+1), candidateBudget-b.Coverage.CheckedCandidates)
				sorted.ClientTimeoutMS = max(1, int(time.Until(deadline).Milliseconds()))
				sorted.BudgetMS = sorted.ClientTimeoutMS
				in.Limit = 500
				if rows, err := r.ep.call(ctx, sorted); err == nil && rows.MenuOrder == sorted.MenuOrder && !rows.CursorRestarted {
					in, resp, localOrder = sorted, rows, false
				}
			}
			if len(resp.Rows) == 0 {
				for _, p := range resp.Results {
					resp.Rows = append(resp.Rows, serviceRow{Path: p})
				}
			}
			if len(items) == 0 && len(resp.Rows) > 0 {
				items = slices.Grow(items, min(len(resp.Rows), candidateBudget))
			}
			accept := func(row serviceRow, prefixWindow int) bool {
				if ctx.Err() != nil || b.Coverage.CheckedCandidates >= candidateBudget {
					return false
				}
				b.Coverage.CheckedCandidates++
				item, ok := r.candidate(row, src, visible, e.protected, req.Query.Filters, accepted, access)
				if !ok {
					return false
				}
				if len(names.clauses) != 0 {
					names.score(&item, window, prefixWindow)
				}
				key := item.key()
				if previous, exists := seen[key]; exists {
					// Overlapping OR probes and the ordinary stream can
					// yield the same name in different ranking windows.
					if prev := &items[previous]; len(names.clauses) != 0 && prev.score < item.score {
						prev.score, prev.pathMatch, prev.highlight = item.score, item.pathMatch, item.highlight
					}
					return true
				}
				seen[key] = len(items)
				if req.Sort == model.SortNameAsc || req.Sort == model.SortNameDesc {
					item.sortName = strings.ToLower(item.name)
				}
				accepted++
				// SeekFS may sort folders by their aggregate disk size.
				// Our contract puts unknown sizes last, even across pages.
				if (req.Sort != model.SortSizeAsc && req.Sort != model.SortSizeDesc) || item.size != nil || folderOnly || in.MenuOrder != "" {
					// Only stop early on a monotone stream. Older services and
					// mixed indexes can return a different order. Check across
					// response boundaries as well as within each response.
					if !localOrder && req.Sort != model.SortRelevance && lastOrdered >= 0 && compareItems(&items[lastOrdered], &item, req.Sort) > 0 {
						localOrder = true
						in.Limit = 500
					}
					lastOrdered = len(items)
					ordered++
				}
				item.stale = resp.ContentStale
				items = append(items, item)
				return true
			}
			if window == 0 && resp.NextCursor != "" && !resp.BudgetExceeded && len(names.probes) != 0 {
				names.promote(ctx, r.ep, in, end, candidateBudget-b.Coverage.CheckedCandidates-len(resp.Rows), accept)
			}
			for _, row := range resp.Rows {
				accept(row, 0)
			}
			if resp.BudgetExceeded || resp.Complete != nil && !*resp.Complete {
				partial = true
				b.Coverage.BudgetExhausted = resp.BudgetExceeded
				break
			}
			if resp.NextCursor == "" {
				break
			}
			if !localOrder && ordered > end {
				more = true
				break
			}
			if resp.NextCursor == in.Cursor || len(resp.Rows) == 0 {
				partial = true
				break
			}
			in.Cursor = resp.NextCursor
			window++
		}
	}
	e.mu.RLock()
	revoked := e.cfg.Revision != cfg.Revision || gen != e.generation
	e.mu.RUnlock()
	if revoked {
		return fail(model.NewError(model.ErrCursorExpired, "search scope changed during search"))
	}
	// Moving integer positions avoids repeatedly copying rows for a local
	// sort. Nothing in the materialized page points into the candidate array.
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return compareItems(&items[i], &items[j], req.Sort) })
	page := order[min(offset, len(items)):min(end, len(items))]
	b.Items = make([]model.SearchItem, 0, len(page))
	for _, i := range page {
		b.Items = append(b.Items, items[i].item(content))
	}
	b.Count.Shown = len(b.Items)
	switch {
	case ctx.Err() != nil:
		b.Completion = model.CompletionDeadlineExceeded
		b.Coverage.Complete = false
		b.Coverage.BudgetExhausted = true
		b.Coverage.State = model.CoverageBudgetExhausted
		if errors.Is(ctx.Err(), context.Canceled) {
			b.Completion = model.CompletionCancelled
			b.Items = nil
			b.Count.Shown = 0
		}
	case capped && !partial:
		// The deterministic local window is complete and can be scrolled,
		// but its coverage of the index is bounded. Never claim an exact count.
		b.Coverage.Complete = false
		b.Coverage.Partial = true
		b.Coverage.State = model.CoverageBudgetExhausted
	case partial:
		b.Coverage.Complete = false
		b.Coverage.Partial = true
		b.Coverage.State = model.CoveragePartialSourceError
		b.Completion = model.CompletionPartial
		if b.Coverage.BudgetExhausted {
			b.Coverage.State = model.CoverageBudgetExhausted
		}
	default:
		if !more && b.Coverage.Complete {
			total := int64(len(items))
			b.Count.Kind = model.CountExact
			b.Count.Matched = &total
		}
	}
	// A deterministic, locally sorted window can still have many pages
	// even if the service has more matches than our candidate ceiling.
	if ctx.Err() == nil && end < candidateBudget && !partial && (end < len(items) || more) {
		b.NextCursor = shared.EncodeCursor(shared.SearchCursor{SnapshotGeneration: gen, PolicyRevision: cfg.Revision, ContentEpoch: cfg.Epoch, Offset: end, IssuedAtUnix: time.Now().Unix()}.Bind(req))
	}
	return b
}
