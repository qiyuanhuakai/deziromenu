package model

import "time"

// SourceMode describes how a source enumerates and monitors files (Spec IDX-001, IDX-005).
type SourceMode string

const (
	SourceModeAuto            SourceMode = "auto"
	SourceModeDirectoryWalk   SourceMode = "directory_walk"
	SourceModeNTFSAccelerated SourceMode = "ntfs_accelerated"
)

// SourceState represents all 11 per-source lifecycle states defined in Spec IDX-002.
type SourceState string

const (
	SourceStateUnconfigured     SourceState = "Unconfigured"
	SourceStateScanning         SourceState = "Scanning"
	SourceStateReady            SourceState = "Ready"
	SourceStateCatchingUp       SourceState = "CatchingUp"
	SourceStatePaused           SourceState = "Paused"
	SourceStateOffline          SourceState = "Offline"
	SourceStatePermissionDenied SourceState = "PermissionDenied"
	SourceStateDegraded         SourceState = "Degraded"
	SourceStateRebuilding       SourceState = "Rebuilding"
	SourceStateCorrupt          SourceState = "Corrupt"
	SourceStateError            SourceState = "Error"
)

// ValidSourceStates returns all 11 spec-mandated IDX-002 source states.
func ValidSourceStates() []SourceState {
	return []SourceState{
		SourceStateUnconfigured,
		SourceStateScanning,
		SourceStateReady,
		SourceStateCatchingUp,
		SourceStatePaused,
		SourceStateOffline,
		SourceStatePermissionDenied,
		SourceStateDegraded,
		SourceStateRebuilding,
		SourceStateCorrupt,
		SourceStateError,
	}
}

// IsValid reports whether s is one of the 11 IDX-002 states.
func (s SourceState) IsValid() bool {
	switch s {
	case SourceStateUnconfigured,
		SourceStateScanning,
		SourceStateReady,
		SourceStateCatchingUp,
		SourceStatePaused,
		SourceStateOffline,
		SourceStatePermissionDenied,
		SourceStateDegraded,
		SourceStateRebuilding,
		SourceStateCorrupt,
		SourceStateError:
		return true
	default:
		return false
	}
}

// FilesystemIdentity describes native filesystem metadata for a source root.
type FilesystemIdentity struct {
	VolumeID      string `json:"volume_id,omitempty"`
	FSType        string `json:"fs_type,omitempty"`
	CaseSensitive bool   `json:"case_sensitive"`
	Removable     bool   `json:"removable,omitempty"`
	Network       bool   `json:"network,omitempty"`
	MountPoint    string `json:"mount_point,omitempty"`
}

// NamePolicy controls filename indexing behavior for a Source (Spec IDX-001).
type NamePolicy struct {
	Enabled          bool     `json:"enabled"`
	ExcludeGlobs     []string `json:"exclude_globs,omitempty"`
	ExcludePaths     []string `json:"exclude_paths,omitempty"`
	FollowSymlinks   bool     `json:"follow_symlinks,omitempty"`
	CrossMountPoints bool     `json:"cross_mount_points,omitempty"`
}

// DefaultContentExcludeGlobs are default content-only exclusions per Spec TXT-003.
// These MUST NOT be silently applied to filename indexing.
var DefaultContentExcludeGlobs = []string{
	"**/.git/**",
	"**/.hg/**",
	"**/.svn/**",
	"**/node_modules/**",
	"**/.venv/**",
	"**/venv/**",
	"**/__pycache__/**",
	"**/target/**",
	"**/dist/**",
	"**/build/**",
	"**/.ssh/**",
	"**/.gnupg/**",
	"**/.aws/**",
}

// ContentPolicy controls explicit content indexing scope and bounds for a Source (Spec TXT-001..003).
type ContentPolicy struct {
	Enabled               bool     `json:"enabled"`
	IncludePaths          []string `json:"include_paths,omitempty"`
	ExcludeGlobs          []string `json:"exclude_globs,omitempty"`
	ExcludePaths          []string `json:"exclude_paths,omitempty"`
	FormatGroups          []string `json:"format_groups,omitempty"`
	ExplicitEncoding      string   `json:"explicit_encoding,omitempty"`
	MaxPlainRawBytes      int64    `json:"max_plain_raw_bytes,omitempty"`
	MaxPlainTextBytes     int64    `json:"max_plain_text_bytes,omitempty"`
	MaxContainerRawBytes  int64    `json:"max_container_raw_bytes,omitempty"`
	MaxContainerTextBytes int64    `json:"max_container_text_bytes,omitempty"`
	// IncludeGitWorktrees MUST default to false per Spec TXT-001.
	IncludeGitWorktrees bool `json:"include_git_worktrees,omitempty"`
}

// DefaultContentPolicy returns the initial safe low-memory content policy (disabled by default).
func DefaultContentPolicy() ContentPolicy {
	return ContentPolicy{
		Enabled:               false,
		ExcludeGlobs:          append([]string(nil), DefaultContentExcludeGlobs...),
		FormatGroups:          []string{"text", "html", "pdf", "ooxml"},
		MaxPlainRawBytes:      8 << 20,  // 8 MiB
		MaxPlainTextBytes:     8 << 20,  // 8 MiB
		MaxContainerRawBytes:  32 << 20, // 32 MiB
		MaxContainerTextBytes: 8 << 20,  // 8 MiB
		IncludeGitWorktrees:   false,
	}
}

// Source represents a user-configured logical search root and its policies (Spec §12.1, IDX-001).
type Source struct {
	SourceID           string             `json:"source_id"`
	Incarnation        uint64             `json:"incarnation"`
	DisplayName        string             `json:"display_name,omitempty"`
	NativeRoot         string             `json:"native_root"`
	NativeRootBytes    []byte             `json:"native_root_bytes,omitempty"`
	FilesystemIdentity FilesystemIdentity `json:"filesystem_identity"`
	Mode               SourceMode         `json:"mode"`
	PolicyRevision     uint64             `json:"policy_revision"`
	ContentEpoch       uint64             `json:"content_epoch"`
	NamePolicy         NamePolicy         `json:"name_policy"`
	ContentPolicy      ContentPolicy      `json:"content_policy"`
	PendingRepair      bool               `json:"pending_repair,omitempty"`
	CreatedAt          time.Time          `json:"created_at,omitempty"`
	UpdatedAt          time.Time          `json:"updated_at,omitempty"`
}

// IndexCounts tracks detailed accounting per source (Spec IDX-001, IDX-002, TXT-003).
type IndexCounts struct {
	Scanned             int64 `json:"scanned"`
	Indexed             int64 `json:"indexed"`
	PendingExtract      int64 `json:"pending_extract"`
	Extracted           int64 `json:"extracted"`
	Skipped             int64 `json:"skipped"`
	Truncated           int64 `json:"truncated"`
	Failed              int64 `json:"failed"`
	Inaccessible        int64 `json:"inaccessible"`
	Offline             int64 `json:"offline"`
	Excluded            int64 `json:"excluded"`
	EncodingUnsupported int64 `json:"encoding_unsupported"`
	FormatUnsupported   int64 `json:"format_unsupported"`
	NotLocal            int64 `json:"not_local"`
	StaleContent        int64 `json:"stale_content"`
}

// Fine-grained IndexStatus.Stage values distinguishing active phases (v0.1.6).
const (
	IndexStageScanning       = "scanning"
	IndexStageCommitting     = "committing"
	IndexStageExtracting     = "extracting"
	IndexStageLoadingContent = "loading_content"
	IndexStageReady          = "ready"
)

// IndexStatus reports the current indexing state of a single source (Spec §12.1, IDX-002, IDX-005).
type IndexStatus struct {
	ContentDormant bool `json:"content_dormant,omitempty"`
	// ContentError does not invalidate a separately served filename index.
	ContentError   string      `json:"content_error,omitempty"`
	SourceID       string      `json:"source_id"`
	Incarnation    uint64      `json:"incarnation"`
	State          SourceState `json:"state"`
	Stage          string      `json:"stage,omitempty"`
	Mode           SourceMode  `json:"mode"`
	RequestedMode  SourceMode  `json:"requested_mode,omitempty"`
	FallbackReason string      `json:"fallback_reason,omitempty"`
	Generation     uint64      `json:"generation"`
	PolicyRevision uint64      `json:"policy_revision"`
	ContentEpoch   uint64      `json:"content_epoch"`
	Coverage       Coverage    `json:"coverage"`
	Counts         IndexCounts `json:"counts"`
	Reason         string      `json:"reason,omitempty"`
	ErrorCode      ErrorCode   `json:"error_code,omitempty"`
	CheckpointTime *time.Time  `json:"checkpoint_time,omitempty"`
	LastSyncTime   *time.Time  `json:"last_sync_time,omitempty"`
	WatchCount     int         `json:"watch_count,omitempty"`
	WatchLimit     int         `json:"watch_limit,omitempty"`
	ProgressKnown  bool        `json:"progress_known"`
}
