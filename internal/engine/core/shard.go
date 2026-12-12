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
)

// IndexedEntry is a physical directory entry stored in a filename index generation.
type IndexedEntry struct {
	DocID             uint32          `json:"doc_id"`
	FileRef           model.FileRef   `json:"file_ref"`
	Name              string          `json:"name"`
	NameFold          string          `json:"name_fold"`
	ParentPath        string          `json:"parent_path"`
	PathFold          string          `json:"path_fold"`
	TypeGroup         model.TypeGroup `json:"type_group"`
	Extension         string          `json:"extension,omitempty"`
	CaseSensitive     bool            `json:"case_sensitive"`
}

// ContentRecord is a persisted content document entry inside a content index generation.
type ContentRecord struct {
	DocID    uint32                `json:"doc_id"`
	Document model.ContentDocument `json:"document"`
}

// GenerationManifest atomically publishes a consistent filename + content index generation (Spec IDX-003).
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
// Cursors NEVER pin a Snapshot; only active in-flight queries call Acquire/Release (Spec IDX-003, QRY-005, AC-QRY-08).
type Snapshot struct {
	Generation     uint64
	PolicyRevision uint64
	ContentEpoch   uint64

	Entries         []IndexedEntry
	EntryByOpaqueID map[string]uint32
	EntryByPathKey  map[string]uint32

	ContentDocs    []ContentRecord
	ContentByEntry map[string]uint32

	NameTrigrams    *MappedTrigramView
	ContentTrigrams *MappedTrigramView

	nameMap    platform.MappedFile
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
		Generation:      gen,
		PolicyRevision:  policyRev,
		ContentEpoch:    contentEpoch,
		EntryByOpaqueID: make(map[string]uint32),
		EntryByPathKey:  make(map[string]uint32),
		ContentByEntry:  make(map[string]uint32),
		activeCancel:    make(map[uint64]func()),
	}
	s.refs.Store(1) // Owner reference
	return s
}

// Acquire pins the snapshot for the lifetime of an active deadline-bounded query.
// Returns (readerID, true) if acquired, or (0, false) if already closed.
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
		if s.nameMap != nil {
			_ = s.nameMap.Close()
			s.nameMap = nil
		}
		if s.contentMap != nil {
			_ = s.contentMap.Close()
			s.contentMap = nil
		}
		s.NameTrigrams = nil
		s.ContentTrigrams = nil
	})
}

// writeShardFile writes a binary shard atomically via a TempFilePrefix temp file + fsync + rename.
// Binary layout:
//   [4] magic "DZSH"
//   [4] formatVersion (model.IndexFormatVersion)
//   [8] metaLen
//   [8] trigramLen
//   [metaLen] JSON metadata array
//   [trigramLen] serialized DZTG trigram index
func writeShardFile(dir, finalName string, metaObj any, trigram *TrigramIndex) (sha256Hex string, sizeBytes int64, err error) {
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
	binary.LittleEndian.PutUint32(header[4:8], uint32(model.IndexFormatVersion))
	binary.LittleEndian.PutUint64(header[8:16], uint64(len(metaBytes)))
	binary.LittleEndian.PutUint64(header[16:24], uint64(len(tgBytes)))

	h := sha256.New()
	_, _ = h.Write(header)
	_, _ = h.Write(metaBytes)
	_, _ = h.Write(tgBytes)
	sumHex := hex.EncodeToString(h.Sum(nil))

	tmpFile, err := os.CreateTemp(dir, TempFilePrefix+"shard-*.tmp")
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
		// On Windows overwrite if destination already exists (not expected for monotonic generations, safe guard).
		_ = os.Remove(finalPath)
		if err2 := os.Rename(tmpPath, finalPath); err2 != nil {
			return "", 0, err2
		}
	}
	cleanup = false
	return sumHex, int64(len(header) + len(metaBytes) + len(tgBytes)), nil
}

// openShardMapped memory-maps a shard file using OS mmap (Windows MapViewOfFile / Linux mmap),
// validates magic, version, and optional SHA-256, and returns the decoded metadata slice + MappedTrigramView.
func openShardMapped(path, expectedSHA256 string, dstMeta any) (platform.MappedFile, *MappedTrigramView, error) {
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
	if ver != model.IndexFormatVersion {
		_ = mf.Close()
		return nil, nil, fmt.Errorf("%w: shard version %d (expected %d)", ErrIncompatibleIndexFormat, ver, model.IndexFormatVersion)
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

	metaSlice := data[24 : 24+metaLen]
	if err := json.Unmarshal(metaSlice, dstMeta); err != nil {
		_ = mf.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrCorruptIndex, err)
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

// ReadManifest loads and validates manifest.json from dir.
func ReadManifest(dir string) (GenerationManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return GenerationManifest{}, err
	}
	var m GenerationManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return GenerationManifest{}, fmt.Errorf("%w: %v", ErrCorruptIndex, err)
	}
	if m.IndexFormatVersion != model.IndexFormatVersion {
		return GenerationManifest{}, fmt.Errorf("%w: manifest version %d (expected %d)", ErrIncompatibleIndexFormat, m.IndexFormatVersion, model.IndexFormatVersion)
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
