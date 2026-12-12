package extractor

import (
	"fmt"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Default resource bounds matching Spec §6 TXT-003 and §15.2.
const (
	DefaultMaxPlainRawBytes       int64 = 8 << 20  // 8 MiB
	DefaultMaxPlainTextBytes      int64 = 8 << 20  // 8 MiB
	DefaultMaxContainerRawBytes   int64 = 32 << 20 // 32 MiB
	DefaultMaxContainerTextBytes  int64 = 8 << 20  // 8 MiB
	HardMaxRawBytes               int64 = 64 << 20 // 64 MiB hard ceiling
	HardMaxTextBytes              int64 = 16 << 20 // 16 MiB hard ceiling
	BinarySniffWindowBytes        int   = 8 << 10  // 8 KiB NUL sniff window
	DefaultMaxWorkers             int   = 1
	MaxAllowedWorkers             int   = 2
	DefaultSoftTimeout                  = 5 * time.Second
	DefaultHardTimeout                  = 10 * time.Second
	DefaultWorkerIdleTimeout            = 30 * time.Second
	DefaultMaxZIPEntries          int   = 2048
	DefaultMaxEntryDecompBytes    int64 = 16 << 20 // 16 MiB per XML entry
	DefaultMaxTotalDecompBytes    int64 = 32 << 20 // 32 MiB total across archive
	DefaultMaxXMLDepth            int   = 64
	MaxSnippetsPerResult          int   = 2
	DefaultSnippetMinRunes        int   = 160
	DefaultSnippetMaxRunes        int   = 240
	DefaultMutatedReadRetries     int   = 2
)

// Status classifies the exact extraction outcome per Spec TXT-002, TXT-003, and AC-TXT-01..09.
type Status string

const (
	StatusOK                  Status = "ok"
	StatusTruncated           Status = "truncated"
	StatusFormatUnsupported   Status = "format_unsupported"
	StatusEncodingUnsupported Status = "encoding_unsupported"
	StatusEncrypted           Status = "encrypted"
	StatusScannedNoText       Status = "scanned_no_text"
	StatusCorrupted           Status = "corrupted"
	StatusUndecodable         Status = "undecodable"
	StatusSizeExceeded        Status = "size_exceeded"
	StatusContentNotLocal     Status = "content_not_local"
	StatusMutatedDuringRead   Status = "mutated_during_read"
	StatusPermissionDenied    Status = "permission_denied"
	StatusTimeout             Status = "timeout"
	StatusCancelled           Status = "cancelled"
	StatusError               Status = "error"
)

// ToModelStatus converts an extractor Status into model.ContentDocStatus.
func (s Status) ToModelStatus() model.ContentDocStatus {
	switch s {
	case StatusOK:
		return model.ContentStatusIndexed
	case StatusTruncated:
		return model.ContentStatusTruncated
	case StatusFormatUnsupported:
		return model.ContentStatusFormatUnsupported
	case StatusEncodingUnsupported:
		return model.ContentStatusEncodingUnsupported
	case StatusEncrypted:
		return model.ContentStatusEncrypted
	case StatusScannedNoText:
		return model.ContentStatusScannedNoText
	case StatusCorrupted:
		return model.ContentStatusCorrupt
	case StatusUndecodable:
		return model.ContentStatusUndecodable
	case StatusSizeExceeded:
		return model.ContentStatusTooLarge
	case StatusContentNotLocal:
		return model.ContentStatusNotLocal
	case StatusMutatedDuringRead:
		return model.ContentStatusStale
	case StatusPermissionDenied:
		return model.ContentStatusPermissionDenied
	case StatusTimeout:
		return model.ContentStatusTimeout
	default:
		return model.ContentStatusError
	}
}

// ToErrorCode maps failure/skip statuses to their canonical model.ErrorCode.
func (s Status) ToErrorCode() model.ErrorCode {
	switch s {
	case StatusOK, StatusTruncated:
		return ""
	case StatusFormatUnsupported:
		return model.ErrFormatUnsupported
	case StatusEncodingUnsupported:
		return model.ErrEncodingUnsupported
	case StatusContentNotLocal:
		return model.ErrContentNotLocal
	case StatusMutatedDuringRead:
		return model.ErrContentStale
	case StatusPermissionDenied:
		return model.ErrPermissionDenied
	case StatusTimeout:
		return model.ErrDeadlineExceeded
	case StatusCancelled:
		return model.ErrCancelled
	case StatusSizeExceeded:
		return model.ErrBudgetExceeded
	default:
		return model.ErrInternal
	}
}

// Priority distinguishes interactive query verification/snippets from background indexing (Spec TXT-004).
type Priority int

const (
	PriorityBackground  Priority = 0
	PriorityInteractive Priority = 1
)

// ContainerCaps bounds archive/container parsing against zip bombs and XML bombs (Spec TXT-003).
type ContainerCaps struct {
	MaxZIPEntries        int   `json:"max_zip_entries"`
	MaxEntryDecompBytes  int64 `json:"max_entry_decomp_bytes"`
	MaxTotalDecompBytes  int64 `json:"max_total_decomp_bytes"`
	MaxXMLDepth          int   `json:"max_xml_depth"`
}

// DefaultContainerCaps returns the Spec TXT-003 container anti-abuse bounds.
func DefaultContainerCaps() ContainerCaps {
	return ContainerCaps{
		MaxZIPEntries:       DefaultMaxZIPEntries,
		MaxEntryDecompBytes: DefaultMaxEntryDecompBytes,
		MaxTotalDecompBytes: DefaultMaxTotalDecompBytes,
		MaxXMLDepth:         DefaultMaxXMLDepth,
	}
}

func (c ContainerCaps) normalized() ContainerCaps {
	def := DefaultContainerCaps()
	if c.MaxZIPEntries <= 0 {
		c.MaxZIPEntries = def.MaxZIPEntries
	}
	if c.MaxEntryDecompBytes <= 0 {
		c.MaxEntryDecompBytes = def.MaxEntryDecompBytes
	}
	if c.MaxTotalDecompBytes <= 0 {
		c.MaxTotalDecompBytes = def.MaxTotalDecompBytes
	}
	if c.MaxXMLDepth <= 0 {
		c.MaxXMLDepth = def.MaxXMLDepth
	}
	return c
}

// FormatSpec describes a registered or explicitly unsupported content format (Spec TXT-002).
type FormatSpec struct {
	FormatID         string   `json:"format_id"`
	Group            string   `json:"group"` // "text", "html", "pdf", "ooxml", "unsupported"
	Extensions       []string `json:"extensions"`
	ExtractorID      string   `json:"extractor_id"`
	ExtractorVersion string   `json:"extractor_version"`
	Supported        bool     `json:"supported"`
	Container        bool     `json:"container"`          // true => runs in isolated worker; never prefix-truncated
	SupportsLines    bool     `json:"supports_lines"`     // true ONLY for plain text
	Notes            string   `json:"notes,omitempty"`
}

// ToModel converts FormatSpec into model.FormatCapability.
func (f FormatSpec) ToModel() model.FormatCapability {
	exts := make([]string, len(f.Extensions))
	copy(exts, f.Extensions)
	return model.FormatCapability{
		FormatID:         f.FormatID,
		Group:            f.Group,
		Extensions:       exts,
		ExtractorID:      f.ExtractorID,
		ExtractorVersion: f.ExtractorVersion,
		Supported:        f.Supported,
		Notes:            f.Notes,
	}
}

// FileVersionInfo captures handle/FD-bound identity and content fingerprint (Spec TXT-003, AC-TXT-09).
type FileVersionInfo struct {
	DeviceID       uint64 `json:"device_id"`
	FileID         uint64 `json:"file_id"`
	Size           int64  `json:"size"`
	ModUnixNano    int64  `json:"mod_unix_nano"`
	ChangeUnixNano int64  `json:"change_unix_nano"`
	Fingerprint    string `json:"fingerprint"` // "sha256:<hex>" of covered raw bytes
	CoveredBytes   int64  `json:"covered_bytes"`
}

// EqualVersion reports whether two handle-bound captures represent the exact same file state.
func (v FileVersionInfo) EqualVersion(other FileVersionInfo) bool {
	return v.DeviceID == other.DeviceID &&
		v.FileID == other.FileID &&
		v.Size == other.Size &&
		v.ModUnixNano == other.ModUnixNano &&
		v.ChangeUnixNano == other.ChangeUnixNano &&
		v.Fingerprint == other.Fingerprint &&
		v.CoveredBytes == other.CoveredBytes
}

// ToModelVersion converts FileVersionInfo to model.FileVersion.
func (v FileVersionInfo) ToModelVersion() model.FileVersion {
	return model.FileVersion{
		SizeBytes:          v.Size,
		SizeKnown:          true,
		ModTimeUnixNano:    v.ModUnixNano,
		ChangeTimeUnixNano: v.ChangeUnixNano,
		Fingerprint:        v.Fingerprint,
		CoveredBytes:       v.CoveredBytes,
	}
}

// SectionSpan maps a byte range in ExtractResult.Text to a verifiable document page/sheet/slide/section.
// Never used to fake source line numbers.
type SectionSpan struct {
	Kind      string `json:"kind"`            // "page", "sheet", "slide", "section"
	Page      int    `json:"page,omitempty"`  // 1-based page number (PDF only)
	Label     string `json:"label"`           // e.g. "Page 2", "Sheet: Q4", "Slide 3", "Document"
	StartByte int    `json:"start_byte"`      // inclusive byte offset in ExtractResult.Text
	EndByte   int    `json:"end_byte"`        // exclusive byte offset in ExtractResult.Text
}

// ExtractRequest configures a single content extraction call.
type ExtractRequest struct {
	NativePath    string
	AllowedRoot   string        // If non-empty, opened handle must resolve within this root.
	Encoding      string        // Optional explicit directory-configured encoding (e.g. "gb18030", "shift-jis", "windows-1252").
	AllowedGroups []string      // Optional format group filter (e.g. ["text", "pdf", "ooxml", "html"]). Empty => all supported groups.
	MaxRawBytes   int64         // Optional override (0 => format default: 8 MiB plain, 32 MiB container).
	MaxTextBytes  int64         // Optional override (0 => default 8 MiB).
	Priority      Priority      // Interactive jumps ahead of Background in the global pool.
	SoftTimeout   time.Duration // Optional per-request soft timeout (0 => pool default 5s).
	HardTimeout   time.Duration // Optional per-request hard timeout (0 => pool default 10s).
	// TestHangMS is a test-only hook passed to the isolated worker to simulate an unresponsive parser (AC-TXT-08).
	TestHangMS int
}

// ExtractResult holds the extracted UTF-8 text, coverage, status, handle-bound version, and verifiable metadata.
type ExtractResult struct {
	Text             string          `json:"text"`
	Status           Status          `json:"status"`
	Reason           string          `json:"reason,omitempty"`
	FormatID         string          `json:"format_id,omitempty"`
	ExtractorID      string          `json:"extractor_id,omitempty"`
	ExtractorVersion string          `json:"extractor_version,omitempty"`
	EncodingUsed     string          `json:"encoding_used,omitempty"`
	Truncated        bool            `json:"truncated,omitempty"`
	IndexedBytes     int64           `json:"indexed_bytes"`
	TotalBytes       int64           `json:"total_bytes"`
	Version          FileVersionInfo `json:"version"`
	HasVerifiedLines bool            `json:"has_verified_lines,omitempty"` // True ONLY for plain text
	Sections         []SectionSpan   `json:"sections,omitempty"`           // Verifiable PDF pages / OOXML sheets/slides/sections
}

// Snippet is an alias for model.Snippet so callers can use extractor.Snippet or model.Snippet interchangeably.
type Snippet = model.Snippet

// TextRange is an alias for model.TextRange.
type TextRange = model.TextRange

// ToModelCoverage constructs a model.ContentCoverage from this result.
func (r *ExtractResult) ToModelCoverage() model.ContentCoverage {
	total := r.TotalBytes
	return model.ContentCoverage{
		IndexedBytes: r.IndexedBytes,
		TotalBytes:   &total,
		Truncated:    r.Truncated,
		Reason:       r.Reason,
	}
}

// IsUsableText reports whether the result contains searchable extracted text.
func (r *ExtractResult) IsUsableText() bool {
	if r == nil {
		return false
	}
	return r.Status == StatusOK || r.Status == StatusTruncated
}

// PoolConfig configures the global shared extractor worker pool (Spec §15.2, TXT-003..004).
type PoolConfig struct {
	MaxWorkers            int           // Default 1, clamped to [1, 2]
	WorkerBinary          string        // Path to deziromenu-extractor; auto-discovered if empty
	SoftTimeout           time.Duration // Default 5s
	HardTimeout           time.Duration // Default 10s
	IdleTimeout           time.Duration // Default 30s
	MaxPlainRawBytes      int64         // Default 8 MiB
	MaxPlainTextBytes     int64         // Default 8 MiB
	MaxContainerRawBytes  int64         // Default 32 MiB
	MaxContainerTextBytes int64         // Default 8 MiB
	ContainerCaps         ContainerCaps
	// AllowInProcessFallback allows extracting containers in-process ONLY when WorkerBinary cannot be located.
	// Defaults to false so production always enforces killable worker isolation.
	AllowInProcessFallback bool
}

// DefaultPoolConfig returns the Spec TXT-003 / §15.2 baseline pool configuration.
func DefaultPoolConfig() PoolConfig {
	return PoolConfig{
		MaxWorkers:            DefaultMaxWorkers,
		SoftTimeout:           DefaultSoftTimeout,
		HardTimeout:           DefaultHardTimeout,
		IdleTimeout:           DefaultWorkerIdleTimeout,
		MaxPlainRawBytes:      DefaultMaxPlainRawBytes,
		MaxPlainTextBytes:     DefaultMaxPlainTextBytes,
		MaxContainerRawBytes:  DefaultMaxContainerRawBytes,
		MaxContainerTextBytes: DefaultMaxContainerTextBytes,
		ContainerCaps:         DefaultContainerCaps(),
	}
}

func clampCap(val, def, hard int64) int64 {
	if val <= 0 {
		return def
	}
	if val > hard {
		return hard
	}
	return val
}

func formatVersionError(status Status, reason string) error {
	return fmt.Errorf("extractor %s: %s", status, reason)
}
