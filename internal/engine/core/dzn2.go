package core

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	// DZN2FormatVersion is the packed binary zero-copy filename shard format version (v0.1.0).
	DZN2FormatVersion = 2

	dzn2Magic       = "DZN2"
	dzn2HeaderBytes = 96
	dzn2DirRecBytes = 12
	dzn2RecBytes    = 36
)

const (
	dzn2FlagIsDir          uint8  = 1 << 0
	dzn2FlagIsSymlink      uint8  = 1 << 1
	dzn2FlagIsOffline      uint8  = 1 << 2
	dzn2FlagSizeKnown      uint8  = 1 << 3
	dzn2FlagIdentityStable uint8  = 1 << 4
	dzn2FlagCaseSensitive  uint8  = 1 << 5
	dzn2FlagLargeSize      uint8  = 1 << 6
	dzn2FlagBackslashSep   uint16 = 1 << 0
)

var typeGroupToByte = map[model.TypeGroup]uint8{
	model.TypeGroupOther:    0,
	model.TypeGroupDocument: 1,
	model.TypeGroupImage:    2,
	model.TypeGroupAudio:    3,
	model.TypeGroupVideo:    4,
	model.TypeGroupCode:     5,
	model.TypeGroupArchive:  6,
	model.TypeGroupApp:      7,
	model.TypeGroupFolder:   8,
}

var byteToTypeGroup = [9]model.TypeGroup{
	model.TypeGroupOther,
	model.TypeGroupDocument,
	model.TypeGroupImage,
	model.TypeGroupAudio,
	model.TypeGroupVideo,
	model.TypeGroupCode,
	model.TypeGroupArchive,
	model.TypeGroupApp,
	model.TypeGroupFolder,
}

// CompactEntryInput is a lightweight transient record used ONLY during shard building
// and immediately discarded after the binary .dzn v2 shard is written & mmap'd.
type CompactEntryInput struct {
	NativePath      string
	ParentPath      string
	Name            string
	DeviceID        uint64
	ObjectID        uint64
	VolumeID        string
	SizeBytes       int64
	ModTimeUnixNano int64
	TypeGroup       model.TypeGroup
	Extension       string
	SourceMask      uint32
	IsDir           bool
	IsSymlink       bool
	IsOffline       bool
	SizeKnown       bool
	IdentityStable  bool
	CaseSensitive   bool
}

// WriteDZN2Shard atomically writes a packed binary zero-copy .dzn v2 filename shard:
//   - Deduplicated parent directory tree (parentDirIdx + segment bytes)
//   - Deduplicated UTF-8 basename arena (shared across identical filenames)
//   - Fixed-width 36-byte packed entry records
//   - Overflow int64 size table (only for files >= 4 GiB)
//   - Zero-copy delta-varint DZTG trigram section
//
// Returns (sha256Hex, sizeBytes, err).
func WriteDZN2Shard(
	dir, finalName string,
	sources []string,
	entries []CompactEntryInput,
) (sha256Hex string, sizeBytes int64, err error) {
	return writeDZN2Shard(dir, finalName, &sourceTable{ids: sources}, entries)
}

func writeDZN2Shard(dir, finalName string, table *sourceTable, entries []CompactEntryInput) (sha256Hex string, sizeBytes int64, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}

	// Sort entries deterministically by canonical path so docID order IS the stable tie-breaker!
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].NativePath != entries[j].NativePath {
			return entries[i].NativePath < entries[j].NativePath
		}
		return entries[i].ObjectID < entries[j].ObjectID
	})

	// 1. Build deduplicated parent directory tree (DirTable + DirArena).
	type dirRec struct {
		parentIdx int32
		segOff    uint32
		segLen    uint16
		flags     uint16
	}
	dirMap := make(map[string]uint32, max(64, len(entries)/16))
	var dirRecs []dirRec
	var dirArena []byte

	var internDir func(p string) uint32
	internDir = func(p string) uint32 {
		if idx, ok := dirMap[p]; ok {
			return idx
		}
		sepFlag := uint16(0)
		if nativeSeparator(p) == '\\' {
			sepFlag = dzn2FlagBackslashSep
		}
		parent := filepath.Dir(p)
		var parentIdx int32 = -1
		seg := p
		if parent != p && parent != "" && parent != "." {
			parentIdx = int32(internDir(parent))
			seg = filepath.Base(p)
		}
		off := uint32(len(dirArena))
		segBytes := []byte(seg)
		if len(segBytes) > 0xFFFF {
			segBytes = segBytes[:0xFFFF]
		}
		dirArena = append(dirArena, segBytes...)
		idx := uint32(len(dirRecs))
		dirRecs = append(dirRecs, dirRec{
			parentIdx: parentIdx,
			segOff:    off,
			segLen:    uint16(len(segBytes)),
			flags:     sepFlag,
		})
		dirMap[p] = idx
		return idx
	}

	// 2. Build deduplicated extension table, deduplicated name arena, packed records, large sizes, and trigrams.
	extMap := make(map[string]uint16, 128)
	exts := []string{""} // idx 0 = no extension
	extMap[""] = 0
	internExt := func(e string) uint16 {
		if idx, ok := extMap[e]; ok {
			return idx
		}
		if len(exts) >= 0xFFFF {
			return 0
		}
		idx := uint16(len(exts))
		exts = append(exts, e)
		extMap[e] = idx
		return idx
	}

	type nameSpan struct {
		off uint32
		ln  uint16
	}
	nameMap := make(map[string]nameSpan, min(len(entries), 65536))
	nameArena := make([]byte, 0, len(entries)*12)
	recBuf := make([]byte, len(entries)*dzn2RecBytes)
	var largeSizes []int64
	var runs deviceRuns

	for i := range entries {
		e := &entries[i]
		runs.add(i, e.DeviceID)
		dirIdx := internDir(e.ParentPath)
		extIdx := internExt(e.Extension)

		span, ok := nameMap[e.Name]
		if !ok {
			nb := []byte(e.Name)
			if len(nb) > 0xFFFF {
				nb = nb[:0xFFFF]
			}
			span = nameSpan{off: uint32(len(nameArena)), ln: uint16(len(nb))}
			nameArena = append(nameArena, nb...)
			nameMap[e.Name] = span
		}

		var flags uint8
		if e.IsDir {
			flags |= dzn2FlagIsDir
		}
		if e.IsSymlink {
			flags |= dzn2FlagIsSymlink
		}
		if e.IsOffline {
			flags |= dzn2FlagIsOffline
		}
		if e.SizeKnown {
			flags |= dzn2FlagSizeKnown
		}
		if e.IdentityStable {
			flags |= dzn2FlagIdentityStable
		}
		if e.CaseSensitive {
			flags |= dzn2FlagCaseSensitive
		}

		var sizeField uint32
		if e.SizeBytes >= 0 && e.SizeBytes <= 0xFFFFFFFF {
			sizeField = uint32(e.SizeBytes)
		} else {
			flags |= dzn2FlagLargeSize
			sizeField = uint32(len(largeSizes))
			largeSizes = append(largeSizes, e.SizeBytes)
		}

		var modSec uint32
		var modMS uint16
		if e.ModTimeUnixNano > 0 {
			sec := e.ModTimeUnixNano / 1e9
			if sec > 0 && sec <= 0xFFFFFFFF {
				modSec = uint32(sec)
				modMS = uint16((e.ModTimeUnixNano % 1e9) / 1e6)
			}
		}

		tgByte := typeGroupToByte[e.TypeGroup]
		base := i * dzn2RecBytes
		binary.LittleEndian.PutUint64(recBuf[base+0:base+8], e.ObjectID)
		binary.LittleEndian.PutUint32(recBuf[base+8:base+12], dirIdx)
		binary.LittleEndian.PutUint32(recBuf[base+12:base+16], span.off)
		binary.LittleEndian.PutUint16(recBuf[base+16:base+18], span.ln)
		binary.LittleEndian.PutUint16(recBuf[base+18:base+20], extIdx)
		binary.LittleEndian.PutUint32(recBuf[base+20:base+24], sizeField)
		binary.LittleEndian.PutUint32(recBuf[base+24:base+28], modSec)
		binary.LittleEndian.PutUint32(recBuf[base+28:base+32], e.SourceMask)
		recBuf[base+32] = tgByte
		recBuf[base+33] = flags
		binary.LittleEndian.PutUint16(recBuf[base+34:base+36], modMS)
	}

	// Release temporary interning maps immediately before 2-pass flat counting-sort trigram build (v0.1.5).
	dirMap = nil
	nameMap = nil
	extMap = nil

	tgBytes := BuildSerializedTrigramsFlat(len(entries), func(docID uint32) string {
		base := int(docID) * dzn2RecBytes
		off := binary.LittleEndian.Uint32(recBuf[base+12 : base+16])
		ln := binary.LittleEndian.Uint16(recBuf[base+16 : base+18])
		nb := nameArena[off : off+uint32(ln)]
		return unsafe.String(unsafe.SliceData(nb), len(nb))
	})

	// Encode compact string tables.
	srcBytes := table.marshal()
	extBytes := encodeStringTable(exts)

	dirTableBuf := make([]byte, len(dirRecs)*dzn2DirRecBytes)
	for i, d := range dirRecs {
		off := i * dzn2DirRecBytes
		binary.LittleEndian.PutUint32(dirTableBuf[off+0:off+4], uint32(d.parentIdx))
		binary.LittleEndian.PutUint32(dirTableBuf[off+4:off+8], d.segOff)
		binary.LittleEndian.PutUint16(dirTableBuf[off+8:off+10], d.segLen)
		binary.LittleEndian.PutUint16(dirTableBuf[off+10:off+12], d.flags)
	}

	largeBuf := make([]byte, len(largeSizes)*8)
	for i, sz := range largeSizes {
		binary.LittleEndian.PutUint64(largeBuf[i*8:(i+1)*8], uint64(sz))
	}

	// Compute section offsets.
	srcOff := uint64(dzn2HeaderBytes + len(runs))
	extOff := srcOff + uint64(len(srcBytes))
	dirTableOff := extOff + uint64(len(extBytes))
	dirArenaOff := dirTableOff + uint64(len(dirTableBuf))
	recTableOff := dirArenaOff + uint64(len(dirArena))
	largeOff := recTableOff + uint64(len(recBuf))
	nameArenaOff := largeOff + uint64(len(largeBuf))
	tgOff := nameArenaOff + uint64(len(nameArena))

	var hdr [dzn2HeaderBytes]byte
	copy(hdr[0:4], dzn2Magic)
	binary.LittleEndian.PutUint32(hdr[4:8], DZN2FormatVersion)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(entries)))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(dirRecs)))
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(len(table.ids)))
	binary.LittleEndian.PutUint32(hdr[20:24], uint32(len(exts)))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(len(largeSizes)))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(len(table.sets)))
	binary.LittleEndian.PutUint64(hdr[32:40], srcOff)
	binary.LittleEndian.PutUint64(hdr[40:48], extOff)
	binary.LittleEndian.PutUint64(hdr[48:56], dirTableOff)
	binary.LittleEndian.PutUint64(hdr[56:64], dirArenaOff)
	binary.LittleEndian.PutUint64(hdr[64:72], recTableOff)
	binary.LittleEndian.PutUint64(hdr[72:80], largeOff)
	binary.LittleEndian.PutUint64(hdr[80:88], nameArenaOff)
	binary.LittleEndian.PutUint64(hdr[88:96], tgOff)

	// Stream sections to temp file while computing SHA-256 (zero full-file duplicate allocation!).
	tmpFile, err := os.CreateTemp(dir, TempFilePrefix+"dzn2-*.tmp")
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

	hasher := sha256.New()
	bw := bufio.NewWriterSize(tmpFile, 256*1024)
	mw := io.MultiWriter(bw, hasher)
	sections := [][]byte{hdr[:], runs, srcBytes, extBytes, dirTableBuf, dirArena, recBuf, largeBuf, nameArena, tgBytes}
	var totalBytes int64
	for _, sec := range sections {
		if len(sec) == 0 {
			continue
		}
		if _, err := mw.Write(sec); err != nil {
			return "", 0, err
		}
		totalBytes += int64(len(sec))
	}
	if err := bw.Flush(); err != nil {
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
	return hex.EncodeToString(hasher.Sum(nil)), totalBytes, nil
}

func encodeStringTable(list []string) []byte {
	total := 0
	for _, s := range list {
		total += 2 + len(s)
	}
	buf := make([]byte, 0, total)
	var lb [2]byte
	for _, s := range list {
		n := len(s)
		if n > 0xFFFF {
			n = 0xFFFF
		}
		binary.LittleEndian.PutUint16(lb[:], uint16(n))
		buf = append(buf, lb[:]...)
		buf = append(buf, s[:n]...)
	}
	return buf
}

func decodeStringTable(data []byte, count int) ([]string, error) {
	if count < 0 || count > len(data)/2 {
		return nil, ErrCorruptIndex
	}
	out := make([]string, 0, count)
	off := 0
	for i := 0; i < count; i++ {
		if off+2 > len(data) {
			return nil, ErrCorruptIndex
		}
		ln := int(binary.LittleEndian.Uint16(data[off : off+2]))
		off += 2
		if off+ln > len(data) {
			return nil, ErrCorruptIndex
		}
		out = append(out, string(data[off:off+ln]))
		off += ln
	}
	return out, nil
}

// MappedNameIndex provides zero-copy read access directly over an OS memory-mapped .dzn v2 file.
// It holds ZERO Go heap slices of entries — only tiny header offsets + small source/ext tables!
type MappedNameIndex struct {
	mf           platform.MappedFile
	data         []byte
	devices      deviceRuns
	entryCount   int
	dirCount     int
	largeCount   int
	sources      []string
	sets         [][]string
	exts         []string
	dirTableOff  uint64
	dirArenaOff  uint64
	dirArenaEnd  uint64
	recTableOff  uint64
	largeOff     uint64
	nameArenaOff uint64
	nameArenaEnd uint64
	trigrams     *MappedTrigramView
}

// OpenDZN2Mapped memory-maps a .dzn v2 binary shard and validates magic, format version, bounds, and SHA-256.
func OpenDZN2Mapped(path, expectedSHA256 string) (*MappedNameIndex, error) {
	mf, err := platform.MapFileReadOnly(path)
	if err != nil {
		return nil, err
	}
	data := mf.Data()
	if len(data) < dzn2HeaderBytes {
		_ = mf.Close()
		return nil, ErrCorruptIndex
	}
	if string(data[0:4]) != dzn2Magic {
		_ = mf.Close()
		// Detect older v1 "DZSH" shard cleanly so Engine triggers automatic rebuild (Spec §17.1 AC-REL-01).
		if string(data[0:4]) == shardMagic {
			return nil, fmt.Errorf("%w: legacy v1 JSON shard detected; rebuild required", ErrIncompatibleIndexFormat)
		}
		return nil, ErrCorruptIndex
	}
	ver := int(binary.LittleEndian.Uint32(data[4:8]))
	if ver != DZN2FormatVersion {
		_ = mf.Close()
		return nil, fmt.Errorf("%w: shard version %d (expected %d)", ErrIncompatibleIndexFormat, ver, DZN2FormatVersion)
	}
	if expectedSHA256 != "" {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != expectedSHA256 {
			_ = mf.Close()
			return nil, fmt.Errorf("%w: checksum mismatch", ErrCorruptIndex)
		}
	}

	entryCount := int(binary.LittleEndian.Uint32(data[8:12]))
	dirCount := int(binary.LittleEndian.Uint32(data[12:16]))
	srcCount := int(binary.LittleEndian.Uint32(data[16:20]))
	extCount := int(binary.LittleEndian.Uint32(data[20:24]))
	largeCount := int(binary.LittleEndian.Uint32(data[24:28]))

	srcOff := binary.LittleEndian.Uint64(data[32:40])
	extOff := binary.LittleEndian.Uint64(data[40:48])
	dirTableOff := binary.LittleEndian.Uint64(data[48:56])
	dirArenaOff := binary.LittleEndian.Uint64(data[56:64])
	recTableOff := binary.LittleEndian.Uint64(data[64:72])
	largeOff := binary.LittleEndian.Uint64(data[72:80])
	nameArenaOff := binary.LittleEndian.Uint64(data[80:88])
	tgOff := binary.LittleEndian.Uint64(data[88:96])

	n := uint64(len(data))
	if srcOff > extOff || extOff > dirTableOff || dirTableOff > dirArenaOff ||
		dirArenaOff > recTableOff || recTableOff > largeOff || largeOff > nameArenaOff ||
		nameArenaOff > tgOff || tgOff > n {
		_ = mf.Close()
		return nil, ErrCorruptIndex
	}
	if srcOff < dzn2HeaderBytes || !deviceRuns(data[dzn2HeaderBytes:srcOff]).valid(entryCount) || uint64(dirCount)*dzn2DirRecBytes != dirArenaOff-dirTableOff ||
		uint64(entryCount)*dzn2RecBytes != largeOff-recTableOff ||
		uint64(largeCount)*8 != nameArenaOff-largeOff {
		_ = mf.Close()
		return nil, ErrCorruptIndex
	}

	sources, err := decodeStringTable(data[srcOff:extOff], srcCount)
	if err != nil {
		_ = mf.Close()
		return nil, err
	}
	sets, err := decodeSourceSets(data[srcOff:extOff], sources, int(binary.LittleEndian.Uint32(data[28:32])))
	if err != nil {
		_ = mf.Close()
		return nil, err
	}
	exts, err := decodeStringTable(data[extOff:dirTableOff], extCount)
	if err != nil {
		_ = mf.Close()
		return nil, err
	}
	tgView, err := OpenMappedTrigramView(data[tgOff:])
	if err != nil {
		_ = mf.Close()
		return nil, err
	}

	return &MappedNameIndex{
		mf:   mf,
		data: data, devices: data[dzn2HeaderBytes:srcOff],
		entryCount:   entryCount,
		dirCount:     dirCount,
		largeCount:   largeCount,
		sources:      sources,
		sets:         sets,
		exts:         exts,
		dirTableOff:  dirTableOff,
		dirArenaOff:  dirArenaOff,
		dirArenaEnd:  recTableOff,
		recTableOff:  recTableOff,
		largeOff:     largeOff,
		nameArenaOff: nameArenaOff,
		nameArenaEnd: tgOff,
		trigrams:     tgView,
	}, nil
}

// Close unmaps the underlying OS memory mapping.
func (m *MappedNameIndex) Close() error {
	if m == nil || m.mf == nil {
		return nil
	}
	err := m.mf.Close()
	m.mf = nil
	m.data = nil
	m.devices = nil
	m.trigrams = nil
	return err
}

func (m *MappedNameIndex) Count() int {
	if m == nil {
		return 0
	}
	return m.entryCount
}
func (m *MappedNameIndex) SizeBytesOnDisk() int64 {
	if m == nil || m.mf == nil {
		return 0
	}
	return m.mf.Size()
}
func (m *MappedNameIndex) Trigrams() *MappedTrigramView {
	if m == nil {
		return nil
	}
	return m.trigrams
}
func (m *MappedNameIndex) Sources() []string {
	if m == nil {
		return nil
	}
	return m.sources
}

func (m *MappedNameIndex) recBase(docID uint32) uint64 {
	return m.recTableOff + uint64(docID)*dzn2RecBytes
}

// NameView returns a zero-copy string view directly into mmap'd memory (valid while snapshot is pinned!).
func (m *MappedNameIndex) NameView(docID uint32) string {
	b := m.NameBytes(docID)
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// NameBytes returns a zero-copy byte slice of the entry's basename directly inside mmap.
func (m *MappedNameIndex) NameBytes(docID uint32) []byte {
	base := m.recBase(docID)
	off := m.nameArenaOff + uint64(binary.LittleEndian.Uint32(m.data[base+12:base+16]))
	ln := uint64(binary.LittleEndian.Uint16(m.data[base+16 : base+18]))
	if off+ln > m.nameArenaEnd {
		return nil
	}
	return m.data[off : off+ln]
}

func (m *MappedNameIndex) ObjectID(docID uint32) uint64 {
	base := m.recBase(docID)
	return binary.LittleEndian.Uint64(m.data[base+0 : base+8])
}

func (m *MappedNameIndex) DirIdx(docID uint32) uint32 {
	base := m.recBase(docID)
	return binary.LittleEndian.Uint32(m.data[base+8 : base+12])
}

func (m *MappedNameIndex) Extension(docID uint32) string {
	base := m.recBase(docID)
	idx := int(binary.LittleEndian.Uint16(m.data[base+18 : base+20]))
	if idx < 0 || idx >= len(m.exts) {
		return ""
	}
	return m.exts[idx]
}

func (m *MappedNameIndex) TypeGroup(docID uint32) model.TypeGroup {
	base := m.recBase(docID)
	v := m.data[base+32]
	if int(v) >= len(byteToTypeGroup) {
		return model.TypeGroupOther
	}
	return byteToTypeGroup[v]
}

func (m *MappedNameIndex) Flags(docID uint32) uint8 {
	base := m.recBase(docID)
	return m.data[base+33]
}

func (m *MappedNameIndex) IsDir(docID uint32) bool     { return m.Flags(docID)&dzn2FlagIsDir != 0 }
func (m *MappedNameIndex) IsSymlink(docID uint32) bool { return m.Flags(docID)&dzn2FlagIsSymlink != 0 }
func (m *MappedNameIndex) IsOffline(docID uint32) bool { return m.Flags(docID)&dzn2FlagIsOffline != 0 }
func (m *MappedNameIndex) SizeKnown(docID uint32) bool { return m.Flags(docID)&dzn2FlagSizeKnown != 0 }
func (m *MappedNameIndex) IdentityStable(docID uint32) bool {
	return m.Flags(docID)&dzn2FlagIdentityStable != 0
}
func (m *MappedNameIndex) CaseSensitive(docID uint32) bool {
	return m.Flags(docID)&dzn2FlagCaseSensitive != 0
}

func (m *MappedNameIndex) SizeBytes(docID uint32) int64 {
	base := m.recBase(docID)
	raw := binary.LittleEndian.Uint32(m.data[base+20 : base+24])
	if m.data[base+33]&dzn2FlagLargeSize != 0 {
		if int(raw) < m.largeCount {
			off := m.largeOff + uint64(raw)*8
			return int64(binary.LittleEndian.Uint64(m.data[off : off+8]))
		}
		return 0
	}
	return int64(raw)
}

func (m *MappedNameIndex) ModTimeUnixNano(docID uint32) int64 {
	base := m.recBase(docID)
	sec := binary.LittleEndian.Uint32(m.data[base+24 : base+28])
	if sec == 0 {
		return 0
	}
	ms := binary.LittleEndian.Uint16(m.data[base+34 : base+36])
	return int64(sec)*1e9 + int64(ms)*1e6
}

func (m *MappedNameIndex) SourceMask(docID uint32) uint32 {
	base := m.recBase(docID)
	return binary.LittleEndian.Uint32(m.data[base+28 : base+32])
}

func (m *MappedNameIndex) SourceMemberships(docID uint32) []string {
	mask := m.SourceMask(docID)
	if m.sets != nil {
		if uint64(mask) >= uint64(len(m.sets)) {
			return nil
		}
		return append([]string(nil), m.sets[mask]...)
	}
	if mask == 0 {
		return nil
	}
	out := make([]string, 0, 2)
	for i, sid := range m.sources {
		if i < 32 && (mask&(1<<uint(i))) != 0 {
			out = append(out, sid)
		}
	}
	return out
}

// ParentPathInto reconstructs the parent directory path for dirIdx into dst (zero heap alloc when dst has capacity!).
func (m *MappedNameIndex) ParentPathInto(dirIdx uint32, dst []byte) []byte {
	dst = dst[:0]
	if m == nil || int(dirIdx) >= m.dirCount {
		return dst
	}
	// Collect chain of segment offsets bottom-up into a tiny stack array (zero heap alloc).
	var local [64]uint32
	chain := local[:0]
	cur := int32(dirIdx)
	sep := byte('/')
	for cur >= 0 && int(cur) < m.dirCount && len(chain) < m.dirCount {
		off := m.dirTableOff + uint64(cur)*dzn2DirRecBytes
		if len(chain) == 0 && binary.LittleEndian.Uint16(m.data[off+10:off+12])&dzn2FlagBackslashSep != 0 {
			sep = '\\'
		}
		chain = append(chain, uint32(cur))
		parent := int32(binary.LittleEndian.Uint32(m.data[off+0 : off+4]))
		if parent >= cur {
			return dst
		} // parents are written before their children
		cur = parent
	}
	for i := len(chain) - 1; i >= 0; i-- {
		off := m.dirTableOff + uint64(chain[i])*dzn2DirRecBytes
		segOff := m.dirArenaOff + uint64(binary.LittleEndian.Uint32(m.data[off+4:off+8]))
		segLen := uint64(binary.LittleEndian.Uint16(m.data[off+8 : off+10]))
		if segOff+segLen > m.dirArenaEnd {
			break
		}
		seg := m.data[segOff : segOff+segLen]
		if len(dst) > 0 && dst[len(dst)-1] != sep {
			dst = append(dst, sep)
		}
		dst = append(dst, seg...)
	}
	return dst
}

// NativePathInto reconstructs the full native path for docID into dst (zero heap alloc!).
func (m *MappedNameIndex) NativePathInto(docID uint32, dst []byte) []byte {
	dirIdx := m.DirIdx(docID)
	dst = m.ParentPathInto(dirIdx, dst)
	name := m.NameBytes(docID)
	sep := byte('/')
	if int(dirIdx) < m.dirCount {
		off := m.dirTableOff + uint64(dirIdx)*dzn2DirRecBytes
		if binary.LittleEndian.Uint16(m.data[off+10:off+12])&dzn2FlagBackslashSep != 0 {
			sep = '\\'
		}
	}
	if len(name) == 0 || len(name) == 1 && name[0] == sep {
		return dst
	}
	if len(dst) > 0 && dst[len(dst)-1] != sep {
		dst = append(dst, sep)
	}
	dst = append(dst, name...)
	return dst
}

// MaterializeEntry allocates a full IndexedEntry for docID (called ONLY for top-K winning results or small delta merges).
func (m *MappedNameIndex) MaterializeEntry(docID uint32, scratch []byte) IndexedEntry {
	parentBytes := m.ParentPathInto(m.DirIdx(docID), scratch)
	parentStr := string(parentBytes)
	fullBytes := m.NativePathInto(docID, scratch)
	fullCopy := make([]byte, len(fullBytes))
	copy(fullCopy, fullBytes)
	fullStr := string(fullCopy)
	nameStr := string(m.NameBytes(docID))
	cs := m.CaseSensitive(docID)
	objID := m.ObjectID(docID)
	idStable := m.IdentityStable(docID)
	opaqueEntryID := platform.ComputeOpaqueEntryID(defaultDomainID, fullCopy, cs)
	fid := platform.FileIdentity{
		ObjectID: objID, DeviceID: m.DeviceID(docID),
		IdentityStable: idStable,
	}
	opaqueObjID := platform.ComputeOpaqueObjectID(defaultDomainID, fid, fullCopy, cs)

	return IndexedEntry{
		DocID: docID, ObjectID: objID, DeviceID: fid.DeviceID,
		FileRef: model.FileRef{
			IndexDomainID:          defaultDomainID,
			OpaqueObjectID:         opaqueObjID,
			OpaqueEntryID:          opaqueEntryID,
			IdentityStable:         idStable,
			SourceMemberships:      m.SourceMemberships(docID),
			CurrentNativePath:      fullStr,
			CurrentNativePathBytes: fullCopy,
			FileVersion: model.FileVersion{
				ModTimeMillis: true, SizeBytes: m.SizeBytes(docID),
				SizeKnown:       m.SizeKnown(docID),
				ModTimeUnixNano: m.ModTimeUnixNano(docID),
			},
			IsDir:     m.IsDir(docID),
			IsSymlink: m.IsSymlink(docID),
			IsOffline: m.IsOffline(docID),
		},
		Name:          nameStr,
		NameFold:      FoldMatchKey(nameStr),
		ParentPath:    parentStr,
		PathFold:      FoldMatchKey(fullStr),
		TypeGroup:     m.TypeGroup(docID),
		Extension:     m.Extension(docID),
		CaseSensitive: cs,
	}
}

// ToCompactInput converts a mapped record back to CompactEntryInput for delta merge during incremental updates.
func (m *MappedNameIndex) ToCompactInput(docID uint32, scratch []byte) CompactEntryInput {
	parentBytes := m.ParentPathInto(m.DirIdx(docID), scratch)
	parentStr := string(parentBytes)
	fullBytes := m.NativePathInto(docID, scratch)
	fullStr := string(fullBytes)
	return CompactEntryInput{
		NativePath: fullStr,
		ParentPath: parentStr,
		Name:       string(m.NameBytes(docID)),
		ObjectID:   m.ObjectID(docID), DeviceID: m.DeviceID(docID),
		SizeBytes:       m.SizeBytes(docID),
		ModTimeUnixNano: m.ModTimeUnixNano(docID),
		TypeGroup:       m.TypeGroup(docID),
		Extension:       m.Extension(docID),
		SourceMask:      m.SourceMask(docID),
		IsDir:           m.IsDir(docID),
		IsSymlink:       m.IsSymlink(docID),
		IsOffline:       m.IsOffline(docID),
		SizeKnown:       m.SizeKnown(docID),
		IdentityStable:  m.IdentityStable(docID),
		CaseSensitive:   m.CaseSensitive(docID),
	}
}

// containsFoldZeroAlloc performs ASCII case-insensitive substring match with ZERO heap allocation,
// falling back to Unicode strings.ToLower only if non-ASCII bytes are present.
func containsFoldZeroAlloc(haystack, foldedNeedle string) (byteIdx int, ok bool) {
	if len(foldedNeedle) == 0 {
		return 0, true
	}
	if len(foldedNeedle) > len(haystack) {
		return -1, false
	}
	asciiOnly := true
	for i := 0; i < len(foldedNeedle); i++ {
		if foldedNeedle[i] >= 0x80 {
			asciiOnly = false
			break
		}
	}
	if asciiOnly {
		for i := 0; i < len(haystack); i++ {
			if haystack[i] >= 0x80 {
				asciiOnly = false
				break
			}
		}
	}
	if asciiOnly {
		n := len(foldedNeedle)
		limit := len(haystack) - n
		first := foldedNeedle[0]
		for i := 0; i <= limit; i++ {
			c := haystack[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != first {
				continue
			}
			matched := true
			for j := 1; j < n; j++ {
				hc := haystack[i+j]
				if hc >= 'A' && hc <= 'Z' {
					hc += 'a' - 'A'
				}
				if hc != foldedNeedle[j] {
					matched = false
					break
				}
			}
			if matched {
				return i, true
			}
		}
		return -1, false
	}
	idx := strings.Index(strings.ToLower(haystack), foldedNeedle)
	return idx, idx >= 0
}

// equalFoldZeroAlloc checks ASCII/Unicode case-insensitive equality without allocating on ASCII.
func equalFoldZeroAlloc(a, foldedB string) bool {
	if len(a) != len(foldedB) {
		return strings.EqualFold(a, foldedB)
	}
	for i := 0; i < len(a); i++ {
		if a[i] >= 0x80 || foldedB[i] >= 0x80 {
			return strings.EqualFold(a, foldedB)
		}
		ca := a[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if ca != foldedB[i] {
			return false
		}
	}
	return true
}

// compareFoldZeroAlloc compares two strings case-insensitively (ASCII zero-alloc fast path).
func compareFoldZeroAlloc(a, b string) int {
	minLen := min(len(a), len(b))
	for i := 0; i < minLen; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			la, lb := strings.ToLower(a), strings.ToLower(b)
			if la < lb {
				return -1
			}
			if la > lb {
				return 1
			}
			return 0
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca < cb {
			return -1
		}
		if ca > cb {
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}
