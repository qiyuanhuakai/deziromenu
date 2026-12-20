package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Common platform errors.
var (
	ErrLockHeld         = errors.New("platform: file lock already held by another process")
	ErrPeerUnauthorized = errors.New("platform: IPC peer UID/SID does not match current user")
	ErrEmptyFile        = errors.New("platform: cannot mmap empty file")
	ErrWatchLimit       = errors.New("platform: filesystem watcher limit reached")
)

// MappedFile represents a read-only OS memory-mapped file (Windows MapViewOfFile or Linux mmap).
// Callers MUST NOT access Data after Close is called.
type MappedFile interface {
	Data() []byte
	Size() int64
	Close() error
}

// FileLock represents an OS-enforced exclusive advisory/mandatory file lock (LockFileEx / flock).
type FileLock interface {
	Path() string
	Release() error
}

// InstanceLockInfo is persisted inside the engine instance lock file so stale PIDs are never killed blindly (Spec §13.4).
type InstanceLockInfo struct {
	InstanceID string          `json:"instance_id"`
	PID        int             `json:"pid"`
	OwnerMode  model.OwnerMode `json:"owner_mode"`
	StartedAt  time.Time       `json:"started_at"`
	IPCAddress string          `json:"ipc_address"`
}

// InstanceLock holds an OS-locked instance file and its metadata.
type InstanceLock struct {
	lock FileLock
	file *os.File
	info InstanceLockInfo
}

// AcquireInstanceLock acquires an exclusive OS lock on lockPath and writes instance metadata.
// If another live process holds the lock, it returns ErrLockHeld along with the existing metadata if readable.
func AcquireInstanceLock(lockPath string, info InstanceLockInfo) (*InstanceLock, *InstanceLockInfo, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, nil, fmt.Errorf("create lock dir: %w", err)
	}
	fl, err := AcquireFileLock(lockPath, false)
	if err != nil {
		if errors.Is(err, ErrLockHeld) {
			existing, _ := ReadInstanceLockInfo(lockPath)
			return nil, existing, ErrLockHeld
		}
		return nil, nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		// On Windows LockFileEx holds its own handle; open with shared write or write through metadata sidecar.
		metaPath := lockPath + ".meta"
		if b, merr := json.Marshal(info); merr == nil {
			_ = os.WriteFile(metaPath, b, 0o600)
		}
		return &InstanceLock{lock: fl, info: info}, nil, nil
	}
	_ = f.Truncate(0)
	if b, merr := json.Marshal(info); merr == nil {
		_, _ = f.Write(b)
		_ = f.Sync()
		_ = os.WriteFile(lockPath+".meta", b, 0o600)
	}
	_ = f.Close()
	return &InstanceLock{lock: fl, info: info}, nil, nil
}

// ReadInstanceLockInfo reads metadata from a lock file or its .meta sidecar without acquiring the lock.
func ReadInstanceLockInfo(lockPath string) (*InstanceLockInfo, error) {
	for _, candidate := range []string{lockPath + ".meta", lockPath} {
		b, err := os.ReadFile(candidate)
		if err != nil || len(b) == 0 {
			continue
		}
		var info InstanceLockInfo
		if err := json.Unmarshal(b, &info); err == nil && info.InstanceID != "" {
			return &info, nil
		}
	}
	return nil, os.ErrNotExist
}

// Info returns the locked instance metadata.
func (l *InstanceLock) Info() InstanceLockInfo {
	if l == nil {
		return InstanceLockInfo{}
	}
	return l.info
}

// Release releases the OS lock and removes the metadata sidecar.
func (l *InstanceLock) Release() error {
	if l == nil {
		return nil
	}
	var err error
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	if l.lock != nil {
		_ = os.Remove(l.lock.Path() + ".meta")
		err = l.lock.Release()
		l.lock = nil
	}
	return err
}

// FileIdentity holds native filesystem object identity and metadata captured via Lstat/GetFileInformationByHandle.
type FileIdentity struct {
	VolumeID           string
	DeviceID           uint64
	ObjectID           uint64 // NTFS FileIndex or POSIX inode
	IdentityStable     bool
	SizeBytes          int64
	SizeKnown          bool
	ModTimeUnixNano    int64
	ChangeTimeUnixNano int64
	IsDir              bool
	IsSymlink          bool // True for POSIX symlinks and Windows reparse points / junctions
	IsOffline          bool // True for Windows cloud placeholders (OFFLINE / RECALL_ON_DATA_ACCESS / RECALL_ON_OPEN)
	Mode               os.FileMode
}

// ProcessStats captures platform-native process resource consumption (Spec §15.1).
type ProcessStats struct {
	CPUTimeMS       uint64
	PrivateBytes    uint64
	WorkingSetBytes uint64
	PSSBytes        uint64
	OpenHandles     int
}

func (s ProcessStats) Usage(role string, pid int) model.ProcessUsage {
	return model.ProcessUsage{Role: role, PID: pid, PrivateBytes: s.PrivateBytes, WorkingSetBytes: s.WorkingSetBytes, CPUTimeMS: s.CPUTimeMS}
}

// WatchEventKind classifies incremental filesystem notifications (Spec IDX-004).
type WatchEventKind int

const (
	WatchEventCreate WatchEventKind = iota + 1
	WatchEventModify
	WatchEventRemove
	WatchEventRename
	WatchEventOverflow
	WatchEventLimitReached
	WatchEventRootRemoved
	WatchEventError
)

// WatchEvent represents a single filesystem change or degradation signal.
type WatchEvent struct {
	Kind      WatchEventKind
	Path      string
	OldPath   string // Populated for WatchEventRename when paired
	IsDir     bool
	Err       error
	Timestamp time.Time
}

// DirectoryRegistrar lets a recursive scanner install inotify watches on
// visited directories without doing an extra traversal beforehand.
type DirectoryRegistrar interface{ WatchDirectory(path string) error }

type WatcherOptions struct {
	RegisterDuringWalk bool
	IgnorePath         func(string) bool
	Root               string
	ExcludePaths       []string
	ExcludeGlobs       []string
	CrossMountPoints   bool
	BufferSize         int
}

// ErrSkipDir can be returned by a WalkDirectory callback to skip descending into a directory.
var ErrSkipDir = filepath.SkipDir

// WalkEntry holds fast batched filesystem metadata obtained during directory enumeration
// without opening per-file handles (v0.1.2 low-CPU/low-RAM directory walk).
type WalkEntry struct {
	Path               string
	ParentPath         string
	Name               string
	SizeBytes          int64
	SizeKnown          bool
	ModTimeUnixNano    int64
	ChangeTimeUnixNano int64
	IsDir              bool
	IsSymlink          bool
	IsOffline          bool
	DeviceID           uint64
	ObjectID           uint64
	IdentityStable     bool
}

// WalkOptions controls fast batched directory walking and cooperative background CPU pacing.
type WalkOptions struct {
	Root             string
	RootDeviceID     uint64
	CrossMountPoints bool
	CaseSensitive    bool
	// LowPriority lowers the walk worker OS thread priority (Windows THREAD_PRIORITY_BELOW_NORMAL).
	LowPriority bool
	// YieldWarmup skips pacing for small directories (< YieldWarmup entries) so unit tests & small folders stay instant.
	YieldWarmup int
	// YieldEvery pauses briefly every N entries after YieldWarmup to keep background CPU quiet.
	YieldEvery int
	// YieldSleep is the cooperative pause duration every YieldEvery entries.
	YieldSleep time.Duration
}

// IsDriveRoot reports whether p is a Windows volume root such as "C:\".
func IsDriveRoot(p string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	c := filepath.Clean(p)
	if len(c) == 3 && ((c[0] >= 'A' && c[0] <= 'Z') || (c[0] >= 'a' && c[0] <= 'z')) && c[1] == ':' && (c[2] == '\\' || c[2] == '/') {
		return true
	}
	return false
}

// DefaultDriveExclusions returns sensible, user-editable volatile OS/cache exclusions when indexing
// a whole Windows drive root (e.g. C:\), preventing WinSxS/Temp/Prefetch/RecycleBin CPU & watcher churn.
func DefaultDriveExclusions(root string) (excludePaths []string, excludeGlobs []string) {
	if !IsDriveRoot(root) {
		return nil, nil
	}
	drive := filepath.Clean(root)
	if !strings.HasSuffix(drive, `\`) {
		drive += `\`
	}
	excludePaths = []string{
		drive + `$Recycle.Bin`,
		drive + `System Volume Information`,
		drive + `Windows\WinSxS`,
		drive + `Windows\Temp`,
		drive + `Windows\Prefetch`,
		drive + `Windows\SoftwareDistribution`,
		drive + `Windows\Logs`,
		drive + `Windows\Installer`,
		drive + `ProgramData\Microsoft\Windows Defender`,
	}
	excludeGlobs = []string{
		"**/AppData/Local/Temp",
		"**/AppData/Local/Temp/**",
	}
	return excludePaths, excludeGlobs
}

// Watcher monitors a directory tree for incremental changes.
type Watcher interface {
	Events() <-chan WatchEvent
	WatchCount() int
	WatchLimit() int
	BackendName() string
	Close() error
}

// IPCListener is a user-private IPC listener (Windows Named Pipe with owner DACL or Linux 0600 UDS in 0700 dir).
type IPCListener interface {
	net.Listener
	IPCAddress() string
}

// IPCConn wraps a verified user-private IPC connection.
type IPCConn interface {
	net.Conn
	PeerUID() int
	PeerVerified() bool
}

// NormalizeRootPath cleans a root path WITHOUT altering case or rewriting native separators on Linux (PORT-002).
func NormalizeRootPath(root string) string {
	if root == "" {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(root)
}

// CanonicalComparePath returns a comparison key for path prefix/membership checks.
// On case-sensitive filesystems it preserves exact bytes; on case-insensitive filesystems it folds ASCII/Unicode case
// ONLY for comparison, never overwriting the real native path (Spec §12.2, PORT-002).
func CanonicalComparePath(nativePath string, caseSensitive bool) string {
	cleaned := filepath.Clean(nativePath)
	if !caseSensitive {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

// PathUnderRoot reports whether candidate is equal to or strictly inside root, respecting case sensitivity
// and without corrupting backslashes in Linux filenames (PORT-002).
func PathUnderRoot(candidate, root string, caseSensitive bool) bool {
	if root == "" || candidate == "" {
		return false
	}
	c, r := filepath.Clean(candidate), filepath.Clean(root)
	// Most comparisons have a byte-identical root or fail in the first
	// component. Avoid copying and folding the entire candidate per policy.
	var rest string
	if tail, ok := strings.CutPrefix(c, r); ok {
		rest = tail
	} else if caseSensitive {
		return false
	} else {
		rest = c
		for _, want := range r {
			if len(rest) == 0 {
				return false
			}
			got, n := utf8.DecodeRuneInString(rest)
			if got != want && unicode.ToLower(got) != unicode.ToLower(want) {
				return false
			}
			rest = rest[n:]
		}
	}
	return rest == "" || r[len(r)-1] == filepath.Separator || rest[0] == filepath.Separator
}

// ComputeOpaqueEntryID derives a deterministic opaque directory entry ID from physical index domain and exact raw path bytes.
// Unlike upstream seekfs directStablePathID (which lowercased paths), this preserves exact case on case-sensitive
// filesystems (so Linux A and a never collide) and preserves arbitrary non-UTF-8 raw path bytes (PORT-002).
func ComputeOpaqueEntryID(domainID string, rawPath []byte, caseSensitive bool) string {
	h := sha256.New()
	_, _ = io.WriteString(h, "entry:v1:")
	_, _ = io.WriteString(h, domainID)
	_, _ = h.Write([]byte{0})
	if !caseSensitive && utf8.Valid(rawPath) {
		_, _ = io.WriteString(h, strings.ToLower(string(rawPath)))
	} else {
		_, _ = h.Write(rawPath)
	}
	sum := h.Sum(nil)
	return "ent_" + hex.EncodeToString(sum[:16])
}

// ComputeOpaqueObjectID derives a deterministic opaque physical file object ID.
// When native filesystem identity is stable (NTFS VolumeSerial+FileIndex or POSIX Dev+Ino), hardlinks to the
// same file share OpaqueObjectID while keeping distinct OpaqueEntryIDs (Spec §12.2).
// When stable identity is unavailable, it degrades explicitly to entry-based identity.
func ComputeOpaqueObjectID(domainID string, id FileIdentity, rawPath []byte, caseSensitive bool) string {
	if id.IdentityStable && id.ObjectID != 0 {
		if id.VolumeID == "" && id.DeviceID != 0 {
			if runtime.GOOS == "windows" {
				id.VolumeID = fmt.Sprintf("winvol:%08x", id.DeviceID)
			} else {
				id.VolumeID = fmt.Sprintf("dev:%d", id.DeviceID)
			}
		}
		return physicalID(domainID, id.VolumeID, id.DeviceID, id.ObjectID)
	}
	// Explicit degradation when filesystem lacks stable file IDs.
	return "obj_fb_" + strings.TrimPrefix(ComputeOpaqueEntryID(domainID, rawPath, caseSensitive), "ent_")
}

// DisplaySafeString renders a possibly non-UTF-8 native path for UI display without mutating the underlying bytes.
// Returns (displayString, lossless).
func DisplaySafeString(raw []byte) (string, bool) {
	if utf8.Valid(raw) {
		return string(raw), true
	}
	var sb strings.Builder
	sb.Grow(len(raw) + 16)
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRune(raw[i:])
		if r == utf8.RuneError && size == 1 {
			fmt.Fprintf(&sb, "\\x%02x", raw[i])
			i++
			continue
		}
		sb.WriteRune(r)
		i += size
	}
	return sb.String(), false
}

// DefaultCaseSensitive returns the platform default case sensitivity when per-filesystem probing is unavailable.
func DefaultCaseSensitive() bool {
	return runtime.GOOS != "windows"
}

func physicalID(domain, volume string, device, object uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("obj:v1:%s:%s:%d:%d", domain, volume, device, object)))
	return "obj_" + hex.EncodeToString(sum[:16])
}

// MatchesReference verifies metadata already read from the final path. Legacy
// Linux DZN2 stored only inode, and old walk deltas omitted the volume label.
// Accept those forms only with a matching canonical entry ID, size and time.
func MatchesReference(ref *model.FileRef, path string, id FileIdentity) bool {
	if ref == nil {
		return true
	}
	v := ref.FileVersion
	if v.SizeKnown && (!id.SizeKnown || v.SizeBytes != id.SizeBytes) {
		return false
	}
	validTime := v.ModTimeUnixNano == 0 || v.ModTimeUnixNano == id.ModTimeUnixNano ||
		v.ModTimeMillis && v.ModTimeUnixNano%1e6 == 0 && v.ModTimeUnixNano/1e6 == id.ModTimeUnixNano/1e6
	if !ref.IdentityStable || !strings.HasPrefix(ref.OpaqueObjectID, "obj_") {
		return validTime
	}
	if !id.IdentityStable {
		return false
	}
	cs := runtime.GOOS != "windows"
	if ComputeOpaqueObjectID(ref.IndexDomainID, id, []byte(path), cs) == ref.OpaqueObjectID {
		return validTime
	}
	if !cs || ref.IndexDomainID != "dom_local" || ref.CurrentNativePath != path || ref.OpaqueEntryID != ComputeOpaqueEntryID(ref.IndexDomainID, []byte(path), cs) ||
		v.ModTimeUnixNano == 0 || !id.IsDir && !v.SizeKnown {
		return false
	}
	if ref.OpaqueObjectID == physicalID(ref.IndexDomainID, "", id.DeviceID, id.ObjectID) {
		return validTime
	}
	return ref.OpaqueObjectID == physicalID(ref.IndexDomainID, "", 0, id.ObjectID) && (validTime ||
		v.ChangeTimeUnixNano == 0 && v.ModTimeUnixNano%1e6 == 0 && v.ModTimeUnixNano/1e6 == id.ModTimeUnixNano/1e6)
}
