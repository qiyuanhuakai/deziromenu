package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	// TempFilePrefix marks temporary uncommitted shard/manifest files owned exclusively by DeziroMenu (Spec IDX-003).
	TempFilePrefix = "deziromenu-tmp-"

	shardMagic = "DZSH"
)

var (
	ErrCorruptIndex            = errors.New("core: index shard or manifest corrupt")
	ErrIncompatibleIndexFormat = errors.New("core: incompatible index format version")
	ErrLegacyIndexFormat       = errors.New("core: legacy v1 index format requires automatic rebuild to v2")
)

// IndexedEntry is a materialized physical directory entry (allocated transiently during scan/merge
// or for final top-K search results; NEVER retained as a full-corpus Go slice in Snapshot!).
type IndexedEntry struct {
	DocID         uint32          `json:"doc_id"`
	DeviceID      uint64          `json:"device_id,omitempty"`
	ObjectID      uint64          `json:"object_id,omitempty"`
	FileRef       model.FileRef   `json:"file_ref"`
	Name          string          `json:"name"`
	NameFold      string          `json:"name_fold"`
	ParentPath    string          `json:"parent_path"`
	PathFold      string          `json:"path_fold"`
	TypeGroup     model.TypeGroup `json:"type_group"`
	Extension     string          `json:"extension,omitempty"`
	CaseSensitive bool            `json:"case_sensitive"`
}

// ContentRecord is a persisted content document entry inside a content index generation.
type ContentRecord struct {
	DocID    uint32                `json:"doc_id"`
	Document model.ContentDocument `json:"document"`
}

// GenerationManifest atomically publishes a consistent filename (DZN2) + content (DZSH) index generation (Spec IDX-003).
type GenerationManifest struct {
	IndexFormatVersion int       `json:"index_format_version"`
	SeekfsBaseline     string    `json:"seekfs_baseline"`
	ForkVersion        string    `json:"fork_version"`
	Generation         uint64    `json:"generation"`
	PolicyRevision     uint64    `json:"policy_revision"`
	ContentEpoch       uint64    `json:"content_epoch"`
	NameShardFile      string    `json:"name_shard_file,omitempty"`
	NameShardSHA256    string    `json:"name_shard_sha256,omitempty"`
	NameEntryCount     int       `json:"name_entry_count"`
	ContentShardFile   string    `json:"content_shard_file,omitempty"`
	ContentShardSHA256 string    `json:"content_shard_sha256,omitempty"`
	ContentDocCount    int       `json:"content_doc_count"`
	PublishedAt        time.Time `json:"published_at"`
}

// Snapshot is an immutable, reference-counted view of a published index generation.
// Filename entries live purely in the OS memory-mapped DZN2 binary shard (NameIndex) with ZERO Go heap slices!
// Cursors NEVER pin a Snapshot; only active in-flight queries call Acquire/Release (Spec IDX-003, QRY-005, AC-QRY-08).
type Snapshot struct {
	Generation     uint64
	PolicyRevision uint64
	ContentEpoch   uint64

	// Zero-copy mmap-backed packed binary filename index (.dzn v2) + its trigram view.
	NameIndex    *MappedNameIndex
	NameTrigrams *MappedTrigramView

	// Bounded explicit-scope content documents + mmap-backed content trigram index (.dzc).
	ContentDocs        []ContentRecord
	ContentTrigrams    *MappedTrigramView
	ContentShardFile   string
	ContentShardSHA256 string

	contentMap platform.MappedFile
	diskBytes  int64

	refs      atomic.Int32
	retired   atomic.Bool
	closeOnce sync.Once

	mu           sync.Mutex
	activeCancel map[uint64]func()
	nextReaderID uint64
}

// NewEmptySnapshot builds a zero-entry initial snapshot.
func NewEmptySnapshot(gen, policyRev, contentEpoch uint64) *Snapshot {
	s := &Snapshot{
		Generation:     gen,
		PolicyRevision: policyRev,
		ContentEpoch:   contentEpoch,
		activeCancel:   make(map[uint64]func()),
	}
	s.refs.Store(1) // Owner reference
	return s
}

// EntryCount returns the number of indexed filename entries in this snapshot without heap allocation.
func (s *Snapshot) EntryCount() int {
	if s == nil || s.NameIndex == nil {
		return 0
	}
	return s.NameIndex.Count()
}

// Acquire pins the snapshot for the lifetime of an active deadline-bounded query.
func (s *Snapshot) Acquire(cancelFn func()) (uint64, bool) {
	if s == nil {
		return 0, false
	}
	for {
		cur := s.refs.Load()
		if cur <= 0 {
			return 0, false
		}
		if s.refs.CompareAndSwap(cur, cur+1) {
			var rid uint64
			if cancelFn != nil {
				s.mu.Lock()
				s.nextReaderID++
				rid = s.nextReaderID
				if s.activeCancel == nil {
					s.activeCancel = make(map[uint64]func())
				}
				s.activeCancel[rid] = cancelFn
				s.mu.Unlock()
			}
			return rid, true
		}
	}
}

// Release releases one query reference; if the snapshot was retired and refs hit 0, unmaps mmaps immediately.
func (s *Snapshot) Release(readerID uint64) {
	if s == nil {
		return
	}
	if readerID != 0 {
		s.mu.Lock()
		delete(s.activeCancel, readerID)
		s.mu.Unlock()
	}
	if s.refs.Add(-1) == 0 {
		s.closeMappings()
	}
}

// Retire drops the owner reference so mappings close as soon as all active readers finish.
func (s *Snapshot) Retire() {
	if s == nil {
		return
	}
	if s.retired.CompareAndSwap(false, true) {
		if s.refs.Add(-1) == 0 {
			s.closeMappings()
		}
	}
}

// CancelActiveReaders cancels all in-flight query contexts still pinned to this retired snapshot
// to enforce the max-1-old-generation retention bound (Spec IDX-003, AC-QRY-08).
func (s *Snapshot) CancelActiveReaders() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancels := make([]func(), 0, len(s.activeCancel))
	for _, fn := range s.activeCancel {
		cancels = append(cancels, fn)
	}
	s.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// ActiveReaders returns the number of active query readers currently holding this snapshot.
func (s *Snapshot) ActiveReaders() int {
	if s == nil {
		return 0
	}
	r := int(s.refs.Load())
	if !s.retired.Load() {
		r--
	}
	if r < 0 {
		return 0
	}
	return r
}

// DiskBytes returns the mapped shard bytes retained by this snapshot.
func (s *Snapshot) DiskBytes() int64 {
	if s == nil {
		return 0
	}
	return s.diskBytes
}

func (s *Snapshot) closeMappings() {
	s.closeOnce.Do(func() {
		if s.NameIndex != nil {
			_ = s.NameIndex.Close()
			s.NameIndex = nil
		}
		if s.contentMap != nil {
			_ = s.contentMap.Close()
			s.contentMap = nil
		}
		s.NameTrigrams = nil
		s.ContentTrigrams = nil
	})
}

// writeContentShardFile writes a bounded explicit-scope content shard (.dzc) atomically via TempFilePrefix + fsync + rename.
func writeContentShardFile(dir, finalName string, metaObj any, trigram *TrigramIndex) (sha256Hex string, sizeBytes int64, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	metaBytes, err := json.Marshal(metaObj)
	if err != nil {
		return "", 0, err
	}
	tgBytes := trigram.Serialize()

	header := make([]byte, 24)
	copy(header[0:4], shardMagic)
	binary.LittleEndian.PutUint32(header[4:8], uint32(DZN2FormatVersion))
	binary.LittleEndian.PutUint64(header[8:16], uint64(len(metaBytes)))
	binary.LittleEndian.PutUint64(header[16:24], uint64(len(tgBytes)))

	h := sha256.New()
	_, _ = h.Write(header)
	_, _ = h.Write(metaBytes)
	_, _ = h.Write(tgBytes)
	sumHex := hex.EncodeToString(h.Sum(nil))

	tmpFile, err := os.CreateTemp(dir, TempFilePrefix+"dzc-*.tmp")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(header); err != nil {
		return "", 0, err
	}
	if _, err := tmpFile.Write(metaBytes); err != nil {
		return "", 0, err
	}
	if _, err := tmpFile.Write(tgBytes); err != nil {
		return "", 0, err
	}
	if err := tmpFile.Sync(); err != nil {
		return "", 0, err
	}
	if err := tmpFile.Close(); err != nil {
		return "", 0, err
	}

	finalPath := filepath.Join(dir, finalName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(finalPath)
		if err2 := os.Rename(tmpPath, finalPath); err2 != nil {
			return "", 0, err2
		}
	}
	cleanup = false
	return sumHex, int64(len(header) + len(metaBytes) + len(tgBytes)), nil
}

// openContentShardMapped memory-maps a .dzc content shard, validates magic/version/checksum, and returns ContentRecords + MappedTrigramView.
func openContentShardMapped(path, expectedSHA256 string, dstMeta any) (platform.MappedFile, *MappedTrigramView, error) {
	mf, err := platform.MapFileReadOnly(path)
	if err != nil {
		return nil, nil, err
	}
	data := mf.Data()
	if len(data) < 24 || string(data[0:4]) != shardMagic {
		_ = mf.Close()
		return nil, nil, ErrCorruptIndex
	}
	ver := int(binary.LittleEndian.Uint32(data[4:8]))
	if ver < DZN2FormatVersion {
		_ = mf.Close()
		return nil, nil, fmt.Errorf("%w: content shard version %d", ErrLegacyIndexFormat, ver)
	}
	if ver > DZN2FormatVersion {
		_ = mf.Close()
		return nil, nil, fmt.Errorf("%w: future content shard version %d (supported %d)", ErrIncompatibleIndexFormat, ver, DZN2FormatVersion)
	}
	if expectedSHA256 != "" {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != expectedSHA256 {
			_ = mf.Close()
			return nil, nil, fmt.Errorf("%w: checksum mismatch", ErrCorruptIndex)
		}
	}
	metaLen := binary.LittleEndian.Uint64(data[8:16])
	tgLen := binary.LittleEndian.Uint64(data[16:24])
	if 24+metaLen+tgLen != uint64(len(data)) {
		_ = mf.Close()
		return nil, nil, ErrCorruptIndex
	}

	// Only a cold open needs JSON decoding. On publication, the exact
	// sorted records are already resident and immutable. Reuse them after
	// validating the shard, including when just the name generation changes.
	if dstMeta != nil {
		metaSlice := data[24 : 24+metaLen]
		if err := json.Unmarshal(metaSlice, dstMeta); err != nil {
			_ = mf.Close()
			return nil, nil, fmt.Errorf("%w: %v", ErrCorruptIndex, err)
		}
	}

	tgSlice := data[24+metaLen:]
	tgView, err := OpenMappedTrigramView(tgSlice)
	if err != nil {
		_ = mf.Close()
		return nil, nil, err
	}
	return mf, tgView, nil
}

// WriteManifestAtomically persists manifest.json via TempFilePrefix + fsync + atomic rename (Spec IDX-003).
func WriteManifestAtomically(dir string, m GenerationManifest) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, TempFilePrefix+"manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	finalPath := filepath.Join(dir, "manifest.json")
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(finalPath)
		if err2 := os.Rename(tmpPath, finalPath); err2 != nil {
			return err2
		}
	}
	cleanup = false
	return nil
}

// ReadManifest loads and validates manifest.json from dir, explicitly distinguishing legacy v1
// (auto-rebuildable per Spec §17.1) from future incompatible versions and corruption.
func ReadManifest(dir string) (GenerationManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return GenerationManifest{}, err
	}
	var m GenerationManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return GenerationManifest{}, fmt.Errorf("%w: %v", ErrCorruptIndex, err)
	}
	if m.IndexFormatVersion > 0 && m.IndexFormatVersion < DZN2FormatVersion {
		return m, fmt.Errorf("%w: manifest version %d < %d", ErrLegacyIndexFormat, m.IndexFormatVersion, DZN2FormatVersion)
	}
	if m.IndexFormatVersion != DZN2FormatVersion {
		return GenerationManifest{}, fmt.Errorf("%w: manifest version %d (expected %d)", ErrIncompatibleIndexFormat, m.IndexFormatVersion, DZN2FormatVersion)
	}
	return m, nil
}

// CleanupOwnTempFiles removes ONLY uncommitted temporary files created by DeziroMenu (prefix TempFilePrefix)
// in dir, leaving all unknown files untouched (Spec IDX-003, AC-IDX-02).
func CleanupOwnTempFiles(dir string) (removed int, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), TempFilePrefix) {
			if rerr := os.Remove(filepath.Join(dir, e.Name())); rerr == nil {
				removed++
			}
		}
	}
	return removed, nil
}
