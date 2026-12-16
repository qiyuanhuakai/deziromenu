package protocol

import (
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HelloParams is sent on connection handshake.
type HelloParams struct {
	ClientName      string `json:"client_name"`
	ClientVersion   string `json:"client_version"`
	ProtocolVersion int    `json:"protocol_version"`
}

// HelloResult is returned by the engine on handshake (Spec §13.1).
type HelloResult struct {
	ProtocolVersion int                      `json:"protocol_version"`
	Version         model.VersionInfo        `json:"version"`
	InstanceID      string                   `json:"instance_id"`
	OwnerMode       model.OwnerMode          `json:"owner_mode"`
	StartedAt       time.Time                `json:"started_at"`
	Capabilities    model.EngineCapabilities `json:"capabilities"`
	Sources         []model.IndexStatus      `json:"sources"`
	EventSeq        uint64                   `json:"event_seq"`
}

// SearchParams matches Spec §13.1 search request payload.
type SearchParams struct {
	// A background query has no panel hide event. Restore an existing
	// idle policy after it finishes, without changing foreground searches.
	Background       bool              `json:"background,omitempty"`
	QuerySequence    uint64            `json:"query_sequence"`
	Scope            model.SearchScope `json:"scope"`
	RawQuery         string            `json:"raw_query,omitempty"`
	Query            model.QueryAST    `json:"query"`
	Sort             model.SortOrder   `json:"sort,omitempty"`
	Limit            int               `json:"limit,omitempty"`
	Cursor           string            `json:"cursor,omitempty"`
	DeadlineMS       int               `json:"deadline_ms,omitempty"`
	IncludePathMatch bool              `json:"include_path_match,omitempty"`
	EnableFuzzy      bool              `json:"enable_fuzzy,omitempty"`
}

// ToSearchRequest converts SearchParams + request ID into a model.SearchRequest.
func (p SearchParams) ToSearchRequest(requestID string) model.SearchRequest {
	limit := p.Limit
	if limit <= 0 {
		limit = DefaultBatchLimit
	}
	if limit > MaxBatchLimit {
		limit = MaxBatchLimit
	}
	deadline := p.DeadlineMS
	if deadline <= 0 {
		if p.Scope == model.ScopeContent {
			deadline = model.DefaultResourceLimits().ContentQueryDeadlineMS
		} else {
			deadline = model.DefaultResourceLimits().FileQueryDeadlineMS
		}
	}
	sortOrder := p.Sort
	if sortOrder == "" {
		sortOrder = model.SortRelevance
	}
	return model.SearchRequest{
		Background:       p.Background,
		RequestID:        requestID,
		QuerySequence:    p.QuerySequence,
		Scope:            p.Scope,
		RawQuery:         p.RawQuery,
		Query:            p.Query,
		Sort:             sortOrder,
		Limit:            limit,
		Cursor:           p.Cursor,
		DeadlineMS:       deadline,
		IncludePathMatch: p.IncludePathMatch,
		EnableFuzzy:      p.EnableFuzzy,
	}
}

// SearchResult is the response payload for method "search".
type SearchResult = model.SearchBatch

// CancelParams requests cancellation of an in-flight request or query sequence.
type CancelParams struct {
	RequestID     string `json:"request_id,omitempty"`
	QuerySequence uint64 `json:"query_sequence,omitempty"`
}

// CancelResult reports whether an active request was found and signalled.
type CancelResult struct {
	Cancelled bool `json:"cancelled"`
}

// SourcesListParams lists configured sources and their statuses.
type SourcesListParams struct{}

// SourcesListResult returns all configured sources, statuses, and global exclusion policies.
type SourcesListResult struct {
	EventSeq                  uint64              `json:"event_seq,omitempty"`
	Sources                   []model.Source      `json:"sources"`
	Statuses                  []model.IndexStatus `json:"statuses"`
	GlobalNameExcludeGlobs    []string            `json:"global_name_exclude_globs,omitempty"`
	GlobalContentExcludeGlobs []string            `json:"global_content_exclude_globs"`
}

// SourcesAddParams registers a new logical search root.
type SourcesAddParams struct {
	NativeRoot      string              `json:"native_root"`
	NativeRootBytes []byte              `json:"native_root_bytes,omitempty"`
	DisplayName     string              `json:"display_name,omitempty"`
	Mode            model.SourceMode    `json:"mode,omitempty"`
	NamePolicy      model.NamePolicy    `json:"name_policy"`
	ContentPolicy   model.ContentPolicy `json:"content_policy"`
}

// SourcesAddResult returns the created source, initial status, and async scan job ID.
type SourcesAddResult struct {
	Source model.Source      `json:"source"`
	Status model.IndexStatus `json:"status"`
	JobID  string            `json:"job_id,omitempty"`
}

// SourcesUpdateParams modifies an existing source's policies.
type SourcesUpdateParams struct {
	SourceID      string               `json:"source_id"`
	DisplayName   *string              `json:"display_name,omitempty"`
	Mode          *model.SourceMode    `json:"mode,omitempty"`
	NamePolicy    *model.NamePolicy    `json:"name_policy,omitempty"`
	ContentPolicy *model.ContentPolicy `json:"content_policy,omitempty"`
}

// SourcesUpdateResult returns the updated source and any triggered job.
type SourcesUpdateResult struct {
	Source model.Source      `json:"source"`
	Status model.IndexStatus `json:"status"`
	JobID  string            `json:"job_id,omitempty"`
}

// SourcesRemoveParams removes a source (never deletes user files).
type SourcesRemoveParams struct {
	SourceID string `json:"source_id"`
}

// SourcesRemoveResult confirms removal and returns the new policy revision.
type SourcesRemoveResult struct {
	Removed        bool   `json:"removed"`
	PolicyRevision uint64 `json:"policy_revision"`
	JobID          string `json:"job_id,omitempty"`
}

// IndexStatusParams queries status for one source or all sources (when SourceID is empty).
type IndexStatusParams struct {
	SourceID string `json:"source_id,omitempty"`
}

// IndexStatusResult returns source statuses and current event sequence.
type IndexStatusResult struct {
	Statuses []model.IndexStatus `json:"statuses"`
	EventSeq uint64              `json:"event_seq"`
}

// IndexControlParams is used by index.pause, index.resume, and index.rebuild.
type IndexControlParams struct {
	SourceID string `json:"source_id,omitempty"`
	// Scope applies to index.rebuild: "all" (default), "names", or "content".
	Scope string `json:"scope,omitempty"`
}

// IndexControlResult returns the asynchronous job_id and immediate status snapshot.
type IndexControlResult struct {
	JobID    string              `json:"job_id,omitempty"`
	Statuses []model.IndexStatus `json:"statuses"`
}

// ContentConfigureParams updates per-source or global content indexing configuration.
type ContentConfigureParams struct {
	SourceID                  string               `json:"source_id,omitempty"`
	ContentPolicy             *model.ContentPolicy `json:"content_policy,omitempty"`
	GlobalContentExcludeGlobs []string             `json:"global_content_exclude_globs"`
	ContentDiskBudgetBytes    *int64               `json:"content_disk_budget_bytes,omitempty"`
	MaxExtractWorkers         *int                 `json:"max_extract_workers,omitempty"`
}

// ContentConfigureResult returns the new fencing tokens and updated source if applicable.
type ContentConfigureResult struct {
	Source         *model.Source `json:"source,omitempty"`
	PolicyRevision uint64        `json:"policy_revision"`
	ContentEpoch   uint64        `json:"content_epoch"`
	JobID          string        `json:"job_id,omitempty"`
}

// ContentClearParams deletes indexed content data without touching source files or filename index.
type ContentClearParams struct {
	SourceID string `json:"source_id,omitempty"`
}

// ContentClearResult returns the incremented content_epoch and cleanup job ID.
type ContentClearResult struct {
	ContentEpoch uint64 `json:"content_epoch"`
	JobID        string `json:"job_id,omitempty"`
}

// DiagnosticsSummaryParams requests engine diagnostics (sanitized by default).
type DiagnosticsSummaryParams struct {
	IncludeUnsanitized bool `json:"include_unsanitized,omitempty"`
}

// DiagnosticsSummaryResult wraps model.DiagnosticsSummary.
type DiagnosticsSummaryResult struct {
	Summary model.DiagnosticsSummary `json:"summary"`
}

// MemorySnapshot captures process memory metrics before/after a memory.trim call (v0.1.2).
type MemorySnapshot struct {
	PrivateBytes    uint64 `json:"private_bytes,omitempty"`
	WorkingSetBytes uint64 `json:"working_set_bytes,omitempty"`
	GoHeapBytes     uint64 `json:"go_heap_bytes"`
}

// MemoryTrimParams requests releasing idle caches and OS working set memory in deziromenud (v0.1.2).
type MemoryTrimParams struct {
	// Optional Windows extension. A pause-only request can carry a future
	// cleanup deadline. Older engines ignore it and do not evict immediately.
	ReleaseAfterMS int64 `json:"release_after_ms,omitempty"`
	// Explicit worker release requires a matching cache cleanup request.
	ReleaseWorkers bool `json:"release_workers,omitempty"`
	// Deprecated. Ignore the old global low-memory flag.
	UnloadIndexes  bool `json:"unload_indexes,omitempty"`
	PanelHidden    bool `json:"panel_hidden,omitempty"`
	ClearCaches    bool `json:"clear_caches,omitempty"`
	TrimWorkingSet bool `json:"trim_working_set,omitempty"`
}

// MemoryTrimResult reports memory statistics before and after trimming.
type MemoryTrimResult struct {
	// If set, cancel this connection's scheduled release using method cancel
	// and this exact request ID. Absent means the caller owns the delay.
	ReleaseID         string         `json:"release_id,omitempty"`
	Before            MemorySnapshot `json:"before"`
	After             MemorySnapshot `json:"after"`
	CachesCleared     int            `json:"caches_cleared"`
	WorkingSetTrimmed bool           `json:"working_set_trimmed"`
}

// DaemonStopParams requests graceful shutdown (owner-authorized only, Spec §13.3).
type DaemonStopParams struct {
	Reason string `json:"reason,omitempty"`
	Force  bool   `json:"force,omitempty"`
}

// DaemonStopResult reports shutdown acceptance and checkpoint status.
type DaemonStopResult struct {
	Accepted            bool `json:"accepted"`
	CheckpointCommitted bool `json:"checkpoint_committed"`
}

// SubscribeParams subscribes to bounded engine events with sequence tracking.
type SubscribeParams struct {
	Topics  []string `json:"topics,omitempty"`
	LastSeq uint64   `json:"last_seq,omitempty"`
}

// SubscribeResult returns the subscription ID and whether the client missed events and must resync.
type SubscribeResult struct {
	// Disconnected is local to the multiplexed IPC client. It closes with this connection.
	Disconnected   <-chan struct{} `json:"-"`
	SubscriptionID string          `json:"subscription_id"`
	CurrentSeq     uint64          `json:"current_seq"`
	ResyncRequired bool            `json:"resync_required"`
}

// UnsubscribeParams cancels an active subscription.
type UnsubscribeParams struct {
	SubscriptionID string `json:"subscription_id"`
}

// UnsubscribeResult reports whether the subscription was removed.
type UnsubscribeResult struct {
	Removed bool `json:"removed"`
}

// JobProgressEvent is published on EventJobProgress.
type JobProgressEvent struct {
	JobID    string            `json:"job_id"`
	SourceID string            `json:"source_id,omitempty"`
	Kind     string            `json:"kind"`
	Done     bool              `json:"done"`
	Counts   model.IndexCounts `json:"counts"`
	Error    *model.AppError   `json:"error,omitempty"`
}

// DaemonStoppingEvent is published on EventDaemonStopping before graceful stop.
type DaemonStoppingEvent struct {
	Reason    string          `json:"reason,omitempty"`
	OwnerMode model.OwnerMode `json:"owner_mode"`
	ErrorCode model.ErrorCode `json:"error_code,omitempty"`
}

// EngineEvent is broadcast to IPC subscribers with a monotonically increasing Seq.
type EngineEvent struct {
	Seq     uint64
	Topic   string
	Payload any
}
