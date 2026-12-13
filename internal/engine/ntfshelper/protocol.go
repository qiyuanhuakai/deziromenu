package ntfshelper

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	// HelperProtocolVersion is independently versioned for the minimal NTFS metadata helper IPC (Spec IDX-005).
	HelperProtocolVersion = 1

	// DefaultPipeName is the Windows Named Pipe for the optional privileged NTFS metadata helper.
	DefaultPipeName = `\\.\pipe\DeziroMenu-ntfs-helper-v1`

	// MaxFrameBytes bounds every helper JSONL frame to 1 MiB.
	MaxFrameBytes = 1 << 20

	// MaxBatchRecords caps each streamed metadata batch for backpressure control (Spec IDX-005).
	MaxBatchRecords = 512

	// DefaultFRNCacheCapacity bounds the helper's in-memory FRN/ancestor cache so the helper
	// NEVER maintains a second full search database (Spec IDX-005, §11.1).
	DefaultFRNCacheCapacity = 16384
)

// Strict method allowlist (Spec IDX-005, AC-SEC-03).
// Any other method (arbitrary command execution, file content reads, app launch, full-volume dump)
// MUST be explicitly rejected!
const (
	MethodHello       = "hello"
	MethodEnumRoot    = "enum_root"
	MethodReadJournal = "read_journal"
	MethodCancel      = "cancel"
	MethodStatus      = "status"
)

// Common helper errors.
var (
	ErrUnsupportedPlatform = errors.New("ntfshelper: NTFS privileged helper is only supported on Windows")
	ErrForbiddenMethod     = errors.New("ntfshelper: forbidden operation (helper is strictly metadata-only)")
	ErrOutOfScopeRoot      = errors.New("ntfshelper: requested root path is invalid or out of scope")
	ErrCallerUnauthorized  = errors.New("ntfshelper: caller token is not authorized to enumerate requested root")
	ErrNotNTFS             = errors.New("ntfshelper: volume is not NTFS")
	ErrJournalUnavailable  = errors.New("ntfshelper: NTFS USN journal unavailable or requires elevation")
	ErrHelperUnavailable   = errors.New("ntfshelper: NTFS helper service is not running")
)

// IsAllowedMethod enforces the strict 5-method metadata-only allowlist (AC-SEC-03).
func IsAllowedMethod(method string) bool {
	switch method {
	case MethodHello, MethodEnumRoot, MethodReadJournal, MethodCancel, MethodStatus:
		return true
	default:
		return false
	}
}

// ValidateRequestedRoot rejects empty, relative, traversal, network/UNC, or raw device roots
// before the helper ever touches a volume handle (Spec IDX-005, AC-SEC-03).
func ValidateRequestedRoot(root string) (volume string, cleaned string, err error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return "", "", fmt.Errorf("%w: empty root path", ErrOutOfScopeRoot)
	}
	// Reject raw device namespace or extended UNC paths that could bypass root scoping.
	if strings.HasPrefix(trimmed, `\\.\`) || strings.HasPrefix(trimmed, `\\?\`) || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", "", fmt.Errorf("%w: UNC or raw device paths are forbidden", ErrOutOfScopeRoot)
	}
	// Reject null bytes and path traversal segments.
	if strings.ContainsRune(trimmed, 0) {
		return "", "", fmt.Errorf("%w: null byte in root path", ErrOutOfScopeRoot)
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '\\' || r == '/' }) {
		if seg == ".." {
			return "", "", fmt.Errorf("%w: path traversal segments are forbidden", ErrOutOfScopeRoot)
		}
	}
	// Must start with a local Windows drive letter like C:\ or D:/Work.
	if len(trimmed) < 2 || trimmed[1] != ':' || !isDriveLetter(trimmed[0]) {
		return "", "", fmt.Errorf("%w: root %q must be a local NTFS drive path", ErrOutOfScopeRoot, trimmed)
	}
	if len(trimmed) == 2 {
		trimmed += `\`
	} else if trimmed[2] != '\\' && trimmed[2] != '/' {
		return "", "", fmt.Errorf("%w: drive-relative path %q is forbidden", ErrOutOfScopeRoot, trimmed)
	}
	vol := strings.ToUpper(trimmed[:2])
	// Normalize slashes to backslashes for Windows NTFS path comparison without lowercasing real path!
	norm := strings.ReplaceAll(trimmed, "/", `\`)
	norm = filepath.Clean(norm)
	if len(norm) == 2 && norm[1] == ':' {
		norm += `\`
	}
	// Preserve canonical uppercase drive letter while keeping directory name case intact.
	norm = vol + norm[2:]
	return vol, norm, nil
}

func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// ChangeKind classifies a USN journal metadata delta.
type ChangeKind string

const (
	ChangeSnapshot   ChangeKind = "snapshot"
	ChangeCreated    ChangeKind = "created"
	ChangeModified   ChangeKind = "modified"
	ChangeDeleted    ChangeKind = "deleted"
	ChangeRenamed    ChangeKind = "renamed"
	ChangeACLRevoked ChangeKind = "acl_revoked"
)

// MetadataRecord is the ONLY file information the helper may return — strictly metadata, NEVER file content (Spec IDX-005).
type MetadataRecord struct {
	FRN                uint64     `json:"frn"`
	ParentFRN          uint64     `json:"parent_frn"`
	Sequence           uint16     `json:"seq,omitempty"`
	Name               string     `json:"name"`
	NativePath         string     `json:"native_path"`
	OldNativePath      string     `json:"old_native_path,omitempty"`
	IsDir              bool       `json:"is_dir,omitempty"`
	IsReparse          bool       `json:"is_reparse,omitempty"`
	IsOffline          bool       `json:"is_offline,omitempty"`
	Attributes         uint32     `json:"attributes,omitempty"`
	SizeBytes          int64      `json:"size_bytes,omitempty"`
	SizeKnown          bool       `json:"size_known,omitempty"`
	ModTimeUnixNano    int64      `json:"mod_time_unix_nano,omitempty"`
	ChangeTimeUnixNano int64      `json:"change_time_unix_nano,omitempty"`
	ChangeKind         ChangeKind `json:"change_kind,omitempty"`
	USN                int64      `json:"usn,omitempty"`
}

// JournalCheckpoint captures a consistent NTFS USN journal resume position.
type JournalCheckpoint struct {
	Volume         string    `json:"volume"`
	VolumeSerial   string    `json:"volume_serial,omitempty"`
	JournalID      uint64    `json:"journal_id"`
	NextUSN        int64     `json:"next_usn"`
	FirstUSN       int64     `json:"first_usn"`
	LowestValidUSN int64     `json:"lowest_valid_usn"`
	CapturedAt     time.Time `json:"captured_at"`
}

// HelperFrame is the versioned JSONL envelope for helper <-> user engine IPC.
type HelperFrame struct {
	V      int             `json:"v"`
	ID     string          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Stream bool            `json:"stream,omitempty"` // True for intermediate batches of a streamed enum_root call
	Done   bool            `json:"done,omitempty"`
	Error  *model.AppError `json:"error,omitempty"`
}

// HelloParams is sent by the user engine when handshaking with the helper.
type HelloParams struct {
	ProtocolVersion int    `json:"protocol_version"`
	ClientName      string `json:"client_name"`
}

// HelloResult is returned by the helper on handshake.
type HelloResult struct {
	ProtocolVersion  int      `json:"protocol_version"`
	AppVersion       string   `json:"app_version"`
	Elevated         bool     `json:"elevated"`
	MetadataOnly     bool     `json:"metadata_only"`
	AllowedMethods   []string `json:"allowed_methods"`
	FRNCacheCapacity int      `json:"frn_cache_capacity"`
}

// EnumRootParams requests caller-authorized metadata batches strictly scoped to RootPath.
type EnumRootParams struct {
	RootPath     string   `json:"root_path"`
	ExcludePaths []string `json:"exclude_paths,omitempty"`
	BatchSize    int      `json:"batch_size,omitempty"`
}

// EnumRootBatch carries one bounded batch of authorized metadata records (and final checkpoint on Done=true).
// ProgressScanned reports cumulative MFT records inspected so far (including during Pass 1 directory discovery)
// so callers can display live scan progress without waiting for Pass 1 to finish (v0.1.5).
type EnumRootBatch struct {
	Records             []MetadataRecord   `json:"records"`
	ProgressScanned     int64              `json:"progress_scanned,omitempty"`
	Checkpoint          *JournalCheckpoint `json:"checkpoint,omitempty"`
	SkippedInaccessible int                `json:"skipped_inaccessible,omitempty"`
	ReparseNotFollowed  int                `json:"reparse_not_followed,omitempty"`
	ResyncRequired      bool               `json:"resync_required,omitempty"`
	ResyncReason        string             `json:"resync_reason,omitempty"`
	Done                bool               `json:"done"`
}

// ReadJournalParams requests authorized USN journal deltas strictly under RootPath since (JournalID, StartUSN).
type ReadJournalParams struct {
	RootPath   string `json:"root_path"`
	JournalID  uint64 `json:"journal_id"`
	StartUSN   int64  `json:"start_usn"`
	MaxRecords int    `json:"max_records,omitempty"`
}

// ReadJournalResult returns scoped journal deltas, updated checkpoint, or explicit resync/disconnect signals.
type ReadJournalResult struct {
	Records            []MetadataRecord  `json:"records"`
	Checkpoint         JournalCheckpoint `json:"checkpoint"`
	ResyncRequired     bool              `json:"resync_required,omitempty"`
	ResyncReason       string            `json:"resync_reason,omitempty"`
	VolumeDisconnected bool              `json:"volume_disconnected,omitempty"`
}

// CancelParams cancels an in-flight enum_root or read_journal stream.
type CancelParams struct {
	RequestID string `json:"request_id"`
}

// CancelResult reports whether an active stream was cancelled.
type CancelResult struct {
	Cancelled bool `json:"cancelled"`
}

// HelperStatus summarizes helper runtime state without exposing any indexed filenames.
type HelperStatus struct {
	ProtocolVersion  int      `json:"protocol_version"`
	AppVersion       string   `json:"app_version"`
	Installed        bool     `json:"installed"`
	Running          bool     `json:"running"`
	Available        bool     `json:"available"`
	Elevated         bool     `json:"elevated"`
	ActiveStreams    int      `json:"active_streams"`
	FRNCacheEntries  int      `json:"frn_cache_entries"`
	FRNCacheCapacity int      `json:"frn_cache_capacity"`
	UptimeSec        int64    `json:"uptime_sec"`
	Reason           string   `json:"reason,omitempty"`
	AllowedMethods   []string `json:"allowed_methods,omitempty"`
}

// WriteHelperFrame serializes a bounded UTF-8 JSONL frame.
func WriteHelperFrame(w io.Writer, f HelperFrame) error {
	if f.V == 0 {
		f.V = HelperProtocolVersion
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(b)+1 > MaxFrameBytes {
		return fmt.Errorf("ntfshelper: frame exceeds %d bytes", MaxFrameBytes)
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// HelperFrameReader reads bounded JSONL frames up to MaxFrameBytes.
type HelperFrameReader struct {
	r *bufio.Reader
}

func NewHelperFrameReader(r io.Reader) *HelperFrameReader {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 64*1024)
	}
	return &HelperFrameReader{r: br}
}

func (fr *HelperFrameReader) ReadFrame() (HelperFrame, error) {
	for {
		var buf []byte
		for {
			part, isPrefix, err := fr.r.ReadLine()
			if err != nil {
				if len(buf) == 0 {
					return HelperFrame{}, err
				}
				if errors.Is(err, io.EOF) {
					buf = append(buf, part...)
					break
				}
				return HelperFrame{}, err
			}
			if len(buf)+len(part) > MaxFrameBytes {
				for isPrefix {
					_, isPrefix, err = fr.r.ReadLine()
					if err != nil {
						break
					}
				}
				return HelperFrame{}, fmt.Errorf("ntfshelper: frame exceeds %d bytes", MaxFrameBytes)
			}
			buf = append(buf, part...)
			if !isPrefix {
				break
			}
		}
		trimmed := bytes.TrimSpace(buf)
		if len(trimmed) == 0 {
			continue
		}
		if !utf8.Valid(trimmed) {
			return HelperFrame{}, fmt.Errorf("ntfshelper: invalid UTF-8 frame")
		}
		var f HelperFrame
		if err := json.Unmarshal(trimmed, &f); err != nil {
			return HelperFrame{}, err
		}
		return f, nil
	}
}
