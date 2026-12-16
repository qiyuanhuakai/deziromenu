package model

import "time"

// SearchScope defines the 4 primary search scopes in DeziroMenu (Spec §3.1).
type SearchScope string

const (
	ScopeAll     SearchScope = "all"     // Apps + filenames (explicitly NOT full-text content)
	ScopeApps    SearchScope = "apps"    // Visible application entries only
	ScopeFiles   SearchScope = "files"   // Filenames and paths
	ScopeContent SearchScope = "content" // Extracted file content within explicit content scope
)

// SortOrder defines supported result ordering modes (Spec QRY-004).
type SortOrder string

const (
	SortRelevance    SortOrder = "relevance"
	SortNameAsc      SortOrder = "name_asc"
	SortNameDesc     SortOrder = "name_desc"
	SortModifiedDesc SortOrder = "modified_desc"
	SortModifiedAsc  SortOrder = "modified_asc"
	SortSizeDesc     SortOrder = "size_desc"
	SortSizeAsc      SortOrder = "size_asc"
)

func (s SortOrder) IsValid() bool {
	switch s {
	case SortRelevance, SortNameAsc, SortNameDesc, SortModifiedDesc, SortModifiedAsc, SortSizeDesc, SortSizeAsc:
		return true
	}
	return false
}

// ValidFor rejects metadata ordering on application entries, which have
// neither a file size nor a modification timestamp.
func (s SortOrder) ValidFor(scope SearchScope) bool {
	return s.IsValid() && (scope != ScopeApps || s == SortRelevance || s == SortNameAsc || s == SortNameDesc)
}

// SearchItemKind distinguishes result object kinds.
type SearchItemKind string

const (
	ItemKindCommand    SearchItemKind = "command"
	ItemKindApp        SearchItemKind = "app"
	ItemKindFile       SearchItemKind = "file"
	ItemKindFolder     SearchItemKind = "folder"
	ItemKindContentHit SearchItemKind = "content_hit"
)

// ActionKind defines stable action identifiers dispatched by UI to AppCore (Spec §8 ACT-001..002).
type ActionKind string

const ActionCopyFiles ActionKind = "copy_files"
const ActionSearchInside ActionKind = "search_inside"

const (
	ActionLaunch         ActionKind = "launch"
	ActionOpen           ActionKind = "open"
	ActionReveal         ActionKind = "reveal"
	ActionCopyPath       ActionKind = "copy_path"
	ActionCopyAppID      ActionKind = "copy_app_id"
	ActionCopyURI        ActionKind = "copy_uri"
	ActionCopyQuotedPath ActionKind = "copy_quoted_path"
	ActionPin            ActionKind = "pin"
	ActionUnpin          ActionKind = "unpin"
	ActionHide           ActionKind = "hide"
	ActionRestore        ActionKind = "restore"
	ActionEdit           ActionKind = "edit"
	ActionDeleteManual   ActionKind = "delete_manual"
	ActionAddToLauncher  ActionKind = "add_to_launcher"
	ActionRetrySource    ActionKind = "retry_source"
	ActionRemoveSource   ActionKind = "remove_source"
)

// TypeGroup is the versioned high-level file/entry classification (Spec QRY-002).
type TypeGroup string

const (
	TypeGroupDocument TypeGroup = "document"
	TypeGroupImage    TypeGroup = "image"
	TypeGroupAudio    TypeGroup = "audio"
	TypeGroupVideo    TypeGroup = "video"
	TypeGroupCode     TypeGroup = "code"
	TypeGroupArchive  TypeGroup = "archive"
	TypeGroupApp      TypeGroup = "app"
	TypeGroupFolder   TypeGroup = "folder"
	TypeGroupOther    TypeGroup = "other"
)

// EntryKindFilter restricts results to files or folders (Spec QRY-003).
type EntryKindFilter string

const (
	EntryKindAny    EntryKindFilter = ""
	EntryKindFile   EntryKindFilter = "file"
	EntryKindFolder EntryKindFilter = "folder"
)

// SizeFilter represents a file size constraint in bytes.
// Folders MUST NOT be matched as 0-byte files (Spec QRY-002).
type SizeFilter struct {
	MinBytes     *int64 `json:"min_bytes,omitempty"`
	MaxBytes     *int64 `json:"max_bytes,omitempty"`
	MinExclusive bool   `json:"min_exclusive,omitempty"`
	MaxExclusive bool   `json:"max_exclusive,omitempty"`
	RawExpr      string `json:"raw_expr,omitempty"`
}

// TimeRangeFilter represents an explicit UTC/local-resolved modification time window (Spec QRY-003).
type TimeRangeFilter struct {
	After   *time.Time `json:"after,omitempty"`
	Before  *time.Time `json:"before,omitempty"`
	RawExpr string     `json:"raw_expr,omitempty"`
}

// QueryFilters holds structured query filters.
// Values within the same dimension combine via OR; different dimensions combine via AND (Spec QRY-002).
type QueryFilters struct {
	Types      []TypeGroup       `json:"types,omitempty"`
	Extensions []string          `json:"extensions,omitempty"`
	Kinds      []EntryKindFilter `json:"kinds,omitempty"`
	InPaths    []string          `json:"in_paths,omitempty"`
	Sizes      []SizeFilter      `json:"sizes,omitempty"`
	Modified   []TimeRangeFilter `json:"modified,omitempty"`
}

// IsEmpty reports whether no filters are set.
func (f QueryFilters) IsEmpty() bool {
	return len(f.Types) == 0 &&
		len(f.Extensions) == 0 &&
		len(f.Kinds) == 0 &&
		len(f.InPaths) == 0 &&
		len(f.Sizes) == 0 &&
		len(f.Modified) == 0
}

// QueryAST is the canonical parsed query representation shared between UI chips, AppCore, IPC, and Engine.
type QueryAST struct {
	Raw               string       `json:"raw,omitempty"`
	Terms             []string     `json:"terms,omitempty"`
	Phrases           []string     `json:"phrases,omitempty"`
	OrGroups          [][]string   `json:"or_groups,omitempty"`
	Filters           QueryFilters `json:"filters,omitempty"`
	ScopeIncompatible []string     `json:"scope_incompatible,omitempty"`
}

// IsEmpty reports whether the query has neither text terms/phrases nor filters.
func (q QueryAST) IsEmpty() bool { return !q.HasText() && q.Filters.IsEmpty() }

func (q QueryAST) HasText() bool {
	return len(q.Terms)+len(q.Phrases)+len(q.OrGroups) > 0
}

// CountKind distinguishes exact, estimated, and unknown match counts (Spec §12.3).
type CountKind string

const (
	CountExact     CountKind = "exact"
	CountEstimated CountKind = "estimated"
	CountUnknown   CountKind = "unknown"
)

// ResultCount reports matched vs shown item counts without blocking first paint.
type ResultCount struct {
	Matched *int64    `json:"matched,omitempty"`
	Shown   int       `json:"shown"`
	Kind    CountKind `json:"kind"`
}

// CoverageState summarizes index/query completeness (Spec §12.3).
type CoverageState string

const (
	CoverageComplete           CoverageState = "complete"
	CoverageBuilding           CoverageState = "building"
	CoveragePartialSourceError CoverageState = "partial_source_error"
	CoverageBudgetExhausted    CoverageState = "budget_exhausted"
	CoverageContentTruncated   CoverageState = "content_truncated"
	CoverageUnconfigured       CoverageState = "unconfigured"
)

// Coverage describes completeness and caveats for an index or search response.
type Coverage struct {
	Complete          bool          `json:"complete"`
	State             CoverageState `json:"state"`
	Building          bool          `json:"building,omitempty"`
	Partial           bool          `json:"partial,omitempty"`
	Truncated         bool          `json:"truncated,omitempty"`
	BudgetExhausted   bool          `json:"budget_exhausted,omitempty"`
	OfflineSources    []string      `json:"offline_sources,omitempty"`
	FailedSources     []string      `json:"failed_sources,omitempty"`
	BuildingSources   []string      `json:"building_sources,omitempty"`
	CheckedCandidates int           `json:"checked_candidates,omitempty"`
	Hint              string        `json:"hint,omitempty"`
}

// CompletionState classifies how a search batch terminated.
type CompletionState string

const (
	CompletionComplete         CompletionState = "complete"
	CompletionPartial          CompletionState = "partial"
	CompletionCancelled        CompletionState = "cancelled"
	CompletionDeadlineExceeded CompletionState = "deadline_exceeded"
	CompletionError            CompletionState = "error"
)

// TextRange specifies a half-open [Start, End) rune offset span for match highlighting.
type TextRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Snippet represents a bounded content excerpt (160-240 Unicode chars, max 2 per item, Spec TXT-004).
// LineNumber is populated ONLY for verified plain-text source line numbers; never faked for PDF/Office.
type Snippet struct {
	Text       string      `json:"text"`
	Highlights []TextRange `json:"highlights,omitempty"`
	LineNumber *int        `json:"line_number,omitempty"`
	PageNumber *int        `json:"page_number,omitempty"`
	Section    string      `json:"section,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
}

// MatchInfo explains why a SearchItem matched and carries highlights/snippets.
type MatchInfo struct {
	Score            float64          `json:"score"`
	MatchedField     string           `json:"matched_field,omitempty"`
	NameHighlights   []TextRange      `json:"name_highlights,omitempty"`
	PathHighlights   []TextRange      `json:"path_highlights,omitempty"`
	Snippets         []Snippet        `json:"snippets,omitempty"`
	ContentStatus    ContentDocStatus `json:"content_status,omitempty"`
	ContentTruncated bool             `json:"content_truncated,omitempty"`
	ContentStale     bool             `json:"content_stale,omitempty"`
}

// TargetRef uniquely identifies the actionable target behind a SearchItem.
type TargetRef struct {
	Kind           SearchItemKind `json:"kind"`
	AppID          string         `json:"app_id,omitempty"`
	FileRef        *FileRef       `json:"file_ref,omitempty"`
	OpaqueTargetID string         `json:"opaque_target_id,omitempty"`
}

// SearchItem is a single bounded search result row (Spec §12.1, §12.3).
// SizeBytes and ModTime are pointers so absent/unknown is distinct from zero.
type SearchItem struct {
	ResultID          string         `json:"result_id"`
	Provider          string         `json:"provider"`
	Kind              SearchItemKind `json:"kind"`
	TargetRef         TargetRef      `json:"target_ref"`
	DisplayName       string         `json:"display_name"`
	DisplayPath       string         `json:"display_path,omitempty"`
	NativePath        string         `json:"native_path,omitempty"`
	AppID             string         `json:"app_id,omitempty"`
	Type              TypeGroup      `json:"type"`
	Extension         string         `json:"extension,omitempty"`
	SizeBytes         *int64         `json:"size_bytes,omitempty"`
	ModTime           *time.Time     `json:"mod_time,omitempty"`
	LastUsedAt        *time.Time     `json:"-"` // Local history only.
	Offline           bool           `json:"offline,omitempty"`
	Stale             bool           `json:"stale,omitempty"`
	Unavailable       bool           `json:"unavailable,omitempty"`
	UnavailableReason string         `json:"unavailable_reason,omitempty"`
	Pinned            bool           `json:"pinned,omitempty"`
	Category          string         `json:"category,omitempty"`
	IconRef           string         `json:"icon_ref,omitempty"`
	AvailableActions  []ActionKind   `json:"available_actions,omitempty"`
	MatchInfo         MatchInfo      `json:"match_info"`
	FoldedFileRef     *FileRef       `json:"folded_file_ref,omitempty"`
}

// SearchRequest is sent from AppCore/CLI to providers/engine (Spec §12.1, §13.1).
type SearchRequest struct {
	// A background query has no panel hide event. Restore an existing
	// idle policy after it finishes, without changing foreground searches.
	Background       bool        `json:"background,omitempty"`
	RequestID        string      `json:"request_id"`
	QuerySequence    uint64      `json:"query_sequence"`
	Scope            SearchScope `json:"scope"`
	RawQuery         string      `json:"raw_query,omitempty"`
	Query            QueryAST    `json:"query"`
	Sort             SortOrder   `json:"sort,omitempty"`
	Limit            int         `json:"limit,omitempty"`
	Cursor           string      `json:"cursor,omitempty"`
	DeadlineMS       int         `json:"deadline_ms,omitempty"`
	IncludePathMatch bool        `json:"include_path_match,omitempty"`
	EnableFuzzy      bool        `json:"enable_fuzzy,omitempty"`
}

// SearchBatch is a single page/provider response (Spec §12.1, QRY-005).
// When Completion == CompletionPartial, NextCursor MUST be empty.
type SearchBatch struct {
	RequestID               string          `json:"request_id"`
	QuerySequence           uint64          `json:"query_sequence"`
	Provider                string          `json:"provider"`
	SnapshotGeneration      uint64          `json:"snapshot_generation"`
	EffectivePolicyRevision uint64          `json:"effective_policy_revision"`
	ContentEpoch            uint64          `json:"content_epoch,omitempty"`
	Items                   []SearchItem    `json:"items"`
	NextCursor              string          `json:"next_cursor,omitempty"`
	Completion              CompletionState `json:"completion"`
	Coverage                Coverage        `json:"coverage"`
	Count                   ResultCount     `json:"count"`
	Error                   *AppError       `json:"error,omitempty"`
}
