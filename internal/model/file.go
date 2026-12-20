package model

import "time"

// FileVersion captures multi-signal version verification state (Spec TXT-003, AC-TXT-09).
// Size, mtime, ctime, and content fingerprint are tracked together so same-size + preserved-mtime
// edits are reliably detected.
type FileVersion struct {
	SizeBytes          int64  `json:"size_bytes,omitempty"`
	SizeKnown          bool   `json:"size_known"`
	ModTimeMillis      bool   `json:"mod_time_millis,omitempty"` // DZN2 truncates timestamps to millisecond precision.
	ModTimeUnixNano    int64  `json:"mod_time_unix_nano,omitempty"`
	ChangeTimeUnixNano int64  `json:"change_time_unix_nano,omitempty"`
	Fingerprint        string `json:"fingerprint,omitempty"`
	CoveredBytes       int64  `json:"covered_bytes,omitempty"`
}

// FileRef models physical file object identity separately from directory entry identity (Spec §12.1, §12.2).
// Hardlinks share OpaqueObjectID while having distinct OpaqueEntryIDs.
// Overlapping sources share a physical entry via SourceMemberships.
type FileRef struct {
	IndexDomainID          string      `json:"index_domain_id"`
	OpaqueObjectID         string      `json:"opaque_object_id"`
	OpaqueEntryID          string      `json:"opaque_entry_id"`
	IdentityStable         bool        `json:"identity_stable"`
	SourceMemberships      []string    `json:"source_memberships,omitempty"`
	CurrentNativePath      string      `json:"current_native_path"`
	CurrentNativePathBytes []byte      `json:"current_native_path_bytes,omitempty"`
	FileVersion            FileVersion `json:"file_version"`
	IsDir                  bool        `json:"is_dir,omitempty"`
	IsSymlink              bool        `json:"is_symlink,omitempty"`
	IsOffline              bool        `json:"is_offline,omitempty"`
}

// ContentDocStatus describes the extraction and freshness status of an indexed content document.
type ContentDocStatus string

const (
	ContentStatusIndexed             ContentDocStatus = "indexed"
	ContentStatusTruncated           ContentDocStatus = "truncated"
	ContentStatusSkipped             ContentDocStatus = "skipped"
	ContentStatusStale               ContentDocStatus = "stale"
	ContentStatusEncrypted           ContentDocStatus = "encrypted"
	ContentStatusScannedNoText       ContentDocStatus = "scanned_no_text"
	ContentStatusCorrupt             ContentDocStatus = "corrupt"
	ContentStatusUndecodable         ContentDocStatus = "undecodable"
	ContentStatusEncodingUnsupported ContentDocStatus = "encoding_unsupported"
	ContentStatusFormatUnsupported   ContentDocStatus = "format_unsupported"
	ContentStatusNotLocal            ContentDocStatus = "not_local"
	ContentStatusTooLarge            ContentDocStatus = "too_large"
	ContentStatusTimeout             ContentDocStatus = "timeout"
	ContentStatusPermissionDenied    ContentDocStatus = "permission_denied"
	ContentStatusError               ContentDocStatus = "error"
)

// ContentCoverage records how much of a source document was extracted (Spec TXT-003).
type ContentCoverage struct {
	IndexedBytes int64  `json:"indexed_bytes"`
	TotalBytes   *int64 `json:"total_bytes,omitempty"`
	Truncated    bool   `json:"truncated"`
	Reason       string `json:"reason,omitempty"`
}

// ContentDocument tracks an extracted content record and its fencing tokens (Spec §12.1, TXT-005).
type ContentDocument struct {
	// Handle identity lives with the immutable extraction that produced
	// SourceVersion. Never persist these OS identifiers or send them over IPC.
	SourceDeviceID    uint64           `json:"-"`
	SourceFileID      uint64           `json:"-"`
	FileRef           FileRef          `json:"file_ref"`
	ExtractorID       string           `json:"extractor_id"`
	ExtractorVersion  string           `json:"extractor_version"`
	SourceVersion     FileVersion      `json:"source_version"`
	Coverage          ContentCoverage  `json:"coverage"`
	Generation        uint64           `json:"generation"`
	PolicyRevision    uint64           `json:"policy_revision"`
	ContentEpoch      uint64           `json:"content_epoch"`
	SourceIncarnation uint64           `json:"source_incarnation"`
	ProfileHash       string           `json:"profile_hash,omitempty"`
	Status            ContentDocStatus `json:"status"`
	ErrorCode         ErrorCode        `json:"error_code,omitempty"`
	ErrorReason       string           `json:"error_reason,omitempty"`
	IndexedAt         time.Time        `json:"indexed_at,omitempty"`
}
