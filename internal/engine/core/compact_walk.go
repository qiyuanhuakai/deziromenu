package core

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// CompactWalkRecord is a 48-byte, ZERO-pointer entry accumulated during ordinary directory scans
// and delta compactions (v0.1.2). Keeping zero Go pointers in the slice eliminates GC pointer
// scanning over 500k–1M+ drive entries and reduces walk peak RAM by ~20x.
type CompactWalkRecord struct {
	ObjectID        uint64
	SizeBytes       int64
	ModTimeUnixNano int64
	ParentIdx       uint32
	NameOff         uint32
	SourceMask      uint32
	NameLen         uint16
	ExtIdx          uint16
	TypeGroup       uint8
	Flags           uint8
	DeviceIdx       uint16
}

// CompactWalkBuilder collects pointer-free CompactWalkRecords directly into flat byte arenas
// for direct DZN2 shard serialization without ever allocating map[string]*IndexedEntry.
type CompactWalkBuilder struct {
	devices        []uint64
	deviceMap      map[uint64]uint16
	deviceOverflow bool
	dirs           []string
	dirSep         []byte
	dirMap         map[string]uint32
	lastParentPath string
	lastParentIdx  uint32

	exts   []string
	extMap map[string]uint16

	nameArena []byte
	records   []CompactWalkRecord
}

// NewCompactWalkBuilder allocates a compact pointer-free walk builder.
func NewCompactWalkBuilder(capHint int) *CompactWalkBuilder {
	if capHint < 64 {
		capHint = 64
	}
	b := &CompactWalkBuilder{
		dirMap:    make(map[string]uint32, max(64, capHint/16)),
		exts:      []string{""},
		extMap:    map[string]uint16{"": 0},
		nameArena: make([]byte, 0, capHint*16),
		records:   make([]CompactWalkRecord, 0, capHint),
	}
	return b
}

// Len returns the number of accumulated records.
func (b *CompactWalkBuilder) Len() int {
	if b == nil {
		return 0
	}
	return len(b.records)
}

func (b *CompactWalkBuilder) internDir(parentPath string) uint32 {
	if len(b.dirs) > 0 && parentPath == b.lastParentPath {
		return b.lastParentIdx
	}
	if idx, ok := b.dirMap[parentPath]; ok {
		b.lastParentPath = parentPath
		b.lastParentIdx = idx
		return idx
	}
	idx := uint32(len(b.dirs))
	b.dirs = append(b.dirs, parentPath)
	sep := nativeSeparator(parentPath)
	b.dirSep = append(b.dirSep, sep)
	b.dirMap[parentPath] = idx
	b.lastParentPath = parentPath
	b.lastParentIdx = idx
	return idx
}

func (b *CompactWalkBuilder) internExt(ext string) uint16 {
	if ext == "" {
		return 0
	}
	if idx, ok := b.extMap[ext]; ok {
		return idx
	}
	if len(b.exts) >= 0xFFFF {
		return 0
	}
	idx := uint16(len(b.exts))
	b.exts = append(b.exts, ext)
	b.extMap[ext] = idx
	return idx
}

// Add appends one compact entry into the pointer-free arenas.
func (b *CompactWalkBuilder) Add(
	parentPath, name string,
	objectID uint64,
	sizeBytes, modTimeUnixNano int64,
	typeGroup model.TypeGroup,
	ext string,
	sourceMask uint32,
	isDir, isSymlink, isOffline, sizeKnown, identityStable, caseSensitive bool,
) int {
	pIdx := b.internDir(parentPath)
	eIdx := b.internExt(ext)

	nLen := len(name)
	if nLen > 0xFFFF {
		nLen = 0xFFFF
	}
	nOff := uint32(len(b.nameArena))
	b.nameArena = append(b.nameArena, name[:nLen]...)

	var flags uint8
	if isDir {
		flags |= dzn2FlagIsDir
	}
	if isSymlink {
		flags |= dzn2FlagIsSymlink
	}
	if isOffline {
		flags |= dzn2FlagIsOffline
	}
	if sizeKnown {
		flags |= dzn2FlagSizeKnown
	}
	if identityStable {
		flags |= dzn2FlagIdentityStable
	}
	if caseSensitive {
		flags |= dzn2FlagCaseSensitive
	}

	idx := len(b.records)
	b.records = append(b.records, CompactWalkRecord{
		ObjectID:        objectID,
		SizeBytes:       sizeBytes,
		ModTimeUnixNano: modTimeUnixNano,
		ParentIdx:       pIdx,
		NameOff:         nOff,
		SourceMask:      sourceMask,
		NameLen:         uint16(nLen),
		ExtIdx:          eIdx,
		TypeGroup:       typeGroupToByte[typeGroup],
		Flags:           flags,
	})
	return idx
}

// AddFromMapped streams a record directly from an existing mmap'd MappedNameIndex with minimal allocation.
func (b *CompactWalkBuilder) AddFromMapped(ni *MappedNameIndex, docID uint32, sourceMask uint32, parentScratch *[]byte) int {
	pb := ni.ParentPathInto(ni.DirIdx(docID), *parentScratch)
	*parentScratch = pb
	// Fast lookup without allocating a string if parent matches lastParentPath or already exists in dirMap!
	var pIdx uint32
	pView := unsafe.String(unsafe.SliceData(pb), len(pb))
	if len(b.dirs) > 0 && pView == b.lastParentPath {
		pIdx = b.lastParentIdx
	} else if idx, ok := b.dirMap[pView]; ok {
		pIdx = idx
		b.lastParentPath = b.dirs[idx]
		b.lastParentIdx = idx
	} else {
		pIdx = b.internDir(string(pb))
	}

	eIdx := b.internExt(ni.Extension(docID))
	nb := ni.NameBytes(docID)
	nLen := len(nb)
	if nLen > 0xFFFF {
		nLen = 0xFFFF
	}
	nOff := uint32(len(b.nameArena))
	b.nameArena = append(b.nameArena, nb[:nLen]...)

	flags := ni.Flags(docID) &^ dzn2FlagLargeSize
	idx := len(b.records)
	b.records = append(b.records, CompactWalkRecord{
		ObjectID: ni.ObjectID(docID), DeviceIdx: b.internDevice(ni.DeviceID(docID)),
		SizeBytes:       ni.SizeBytes(docID),
		ModTimeUnixNano: ni.ModTimeUnixNano(docID),
		ParentIdx:       pIdx,
		NameOff:         nOff,
		SourceMask:      sourceMask,
		NameLen:         uint16(nLen),
		ExtIdx:          eIdx,
		TypeGroup:       typeGroupToByte[ni.TypeGroup(docID)],
		Flags:           flags,
	})
	return idx
}

// AddFromIndexedEntry appends a materialized IndexedEntry (e.g., from a small delta upsert) into the builder.
func (b *CompactWalkBuilder) AddFromIndexedEntry(ent *IndexedEntry, sourceMask uint32) int {
	i := b.Add(
		ent.ParentPath,
		ent.Name,
		ent.ObjectID,
		ent.FileRef.FileVersion.SizeBytes,
		ent.FileRef.FileVersion.ModTimeUnixNano,
		ent.TypeGroup,
		ent.Extension,
		sourceMask,
		ent.FileRef.IsDir,
		ent.FileRef.IsSymlink,
		ent.FileRef.IsOffline,
		ent.FileRef.FileVersion.SizeKnown,
		ent.FileRef.IdentityStable,
		ent.CaseSensitive,
	)
	b.records[i].DeviceIdx = b.internDevice(ent.DeviceID)
	return i
}

func (b *CompactWalkBuilder) nameBytes(rec *CompactWalkRecord) []byte {
	return b.nameArena[rec.NameOff : rec.NameOff+uint32(rec.NameLen)]
}

func (b *CompactWalkBuilder) nativePathByteAt(rec *CompactWalkRecord, pos int) (byte, bool) {
	parent := b.dirs[rec.ParentIdx]
	pLen := len(parent)
	if pos < pLen {
		return parent[pos], true
	}
	nb := b.nameBytes(rec)
	if len(nb) == 0 || (len(nb) == 1 && nb[0] == b.dirSep[rec.ParentIdx]) {
		return 0, false
	}
	hasSep := pLen > 0 && parent[pLen-1] != b.dirSep[rec.ParentIdx]
	rem := pos - pLen
	if hasSep {
		if rem == 0 {
			return b.dirSep[rec.ParentIdx], true
		}
		rem--
	}
	if rem < len(nb) {
		return nb[rem], true
	}
	return 0, false
}

func (b *CompactWalkBuilder) compareRecords(idxA, idxB uint32) int {
	a := &b.records[idxA]
	c := &b.records[idxB]
	// Fast path when both files share the same parent directory!
	if a.ParentIdx == c.ParentIdx && a.NameLen > 1 && c.NameLen > 1 {
		cmp := bytes.Compare(b.nameBytes(a), b.nameBytes(c))
		if cmp != 0 {
			return cmp
		}
		if a.ObjectID < c.ObjectID {
			return -1
		}
		if a.ObjectID > c.ObjectID {
			return 1
		}
		return 0
	}
	// Compare the common span in one operation. When one parent is a
	// prefix of the other, a separator and the next byte still decide
	// order (for example /a/b vs /a-1/x). Compare only that tail by hand.
	pa, pc := b.dirs[a.ParentIdx], b.dirs[c.ParentIdx]
	n := min(len(pa), len(pc))
	if order := strings.Compare(pa[:n], pc[:n]); order != 0 {
		return order
	}
	for pos := n; ; pos++ {
		ba, oka := b.nativePathByteAt(a, pos)
		bc, okc := b.nativePathByteAt(c, pos)
		if !oka && !okc {
			break
		}
		if !oka {
			return -1
		}
		if !okc {
			return 1
		}
		if ba != bc {
			if ba < bc {
				return -1
			}
			return 1
		}
	}
	if a.ObjectID < c.ObjectID {
		return -1
	}
	if a.ObjectID > c.ObjectID {
		return 1
	}
	return 0
}

// WriteDZN2ShardFromCompact serializes a CompactWalkBuilder directly to a packed binary DZN2
// shard without ever materializing []CompactEntryInput or map[string]*IndexedEntry.
func WriteDZN2ShardFromCompact(
	dir, finalName string,
	sources []string,
	b *CompactWalkBuilder,
) (sha256Hex string, sizeBytes int64, err error) {
	return writeDZN2ShardFromCompact(dir, finalName, &sourceTable{ids: sources}, b)
}

func writeDZN2ShardFromCompact(dir, finalName string, table *sourceTable, b *CompactWalkBuilder) (sha256Hex string, sizeBytes int64, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}

	if b != nil && b.deviceOverflow {
		return "", 0, errors.New("too many devices in shard")
	}
	n := b.Len()
	// Sort 4-byte indices instead of swapping 48-byte records.
	order := make([]uint32, n)
	for i := 0; i < n; i++ {
		order[i] = uint32(i)
	}
	slices.SortFunc(order, b.compareRecords)

	// 1. Build deduplicated parent directory tree (DirTable + DirArena) directly from b.dirs!
	type dirRec struct {
		parentIdx int32
		segOff    uint32
		segLen    uint16
		flags     uint16
	}
	dirTreeMap := make(map[string]uint32, max(64, len(b.dirs)))
	var dirRecs []dirRec
	var dirArena []byte

	var internTreeDir func(p string) uint32
	internTreeDir = func(p string) uint32 {
		if idx, ok := dirTreeMap[p]; ok {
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
			parentIdx = int32(internTreeDir(parent))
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
		dirTreeMap[p] = idx
		return idx
	}

	// Pre-map each builder dir index -> DZN2 dirTable index once (O(numDirs), NOT O(numFiles)!).
	dirRemap := make([]uint32, len(b.dirs))
	for i, dp := range b.dirs {
		dirRemap[i] = internTreeDir(dp)
	}
	dirTreeMap = nil

	// 2. Build deduplicated name arena, packed 36-byte records, large sizes, and trigrams.
	type nameSpan struct {
		off uint32
		ln  uint16
	}
	nameMap := make(map[string]nameSpan, min(n, 65536))
	nameArena := make([]byte, 0, min(len(b.nameArena), n*16))
	recBuf := make([]byte, n*dzn2RecBytes)
	var largeSizes []int64
	var runs deviceRuns

	for outIdx, recIdx := range order {
		rec := &b.records[recIdx]
		runs.add(outIdx, b.device(rec.DeviceIdx))
		dirIdx := dirRemap[rec.ParentIdx]
		nb := b.nameBytes(rec)
		nameView := unsafe.String(unsafe.SliceData(nb), len(nb))

		span, ok := nameMap[nameView]
		if !ok {
			span = nameSpan{off: uint32(len(nameArena)), ln: uint16(len(nb))}
			nameArena = append(nameArena, nb...)
			// b.nameArena is immutable for the duration of WriteDZN2ShardFromCompact,
			// so nameView is a zero-alloc stable map key that does not pin grown nameArena buffers.
			nameMap[nameView] = span
		}

		flags := rec.Flags &^ dzn2FlagLargeSize
		var sizeField uint32
		if rec.SizeBytes >= 0 && rec.SizeBytes <= 0xFFFFFFFF {
			sizeField = uint32(rec.SizeBytes)
		} else {
			flags |= dzn2FlagLargeSize
			sizeField = uint32(len(largeSizes))
			largeSizes = append(largeSizes, rec.SizeBytes)
		}

		var modSec uint32
		var modMS uint16
		if rec.ModTimeUnixNano > 0 {
			sec := rec.ModTimeUnixNano / 1e9
			if sec > 0 && sec <= 0xFFFFFFFF {
				modSec = uint32(sec)
				modMS = uint16((rec.ModTimeUnixNano % 1e9) / 1e6)
			}
		}

		base := outIdx * dzn2RecBytes
		binary.LittleEndian.PutUint64(recBuf[base+0:base+8], rec.ObjectID)
		binary.LittleEndian.PutUint32(recBuf[base+8:base+12], dirIdx)
		binary.LittleEndian.PutUint32(recBuf[base+12:base+16], span.off)
		binary.LittleEndian.PutUint16(recBuf[base+16:base+18], span.ln)
		binary.LittleEndian.PutUint16(recBuf[base+18:base+20], rec.ExtIdx)
		binary.LittleEndian.PutUint32(recBuf[base+20:base+24], sizeField)
		binary.LittleEndian.PutUint32(recBuf[base+24:base+28], modSec)
		binary.LittleEndian.PutUint32(recBuf[base+28:base+32], rec.SourceMask)
		recBuf[base+32] = rec.TypeGroup
		recBuf[base+33] = flags
		binary.LittleEndian.PutUint16(recBuf[base+34:base+36], modMS)
	}

	// Release temporary maps immediately before 2-pass flat counting-sort trigram build (v0.1.5).
	nameMap = nil
	order = nil
	dirRemap = nil

	tgBytes := BuildSerializedTrigramsFlat(n, func(docID uint32) string {
		base := int(docID) * dzn2RecBytes
		off := binary.LittleEndian.Uint32(recBuf[base+12 : base+16])
		ln := binary.LittleEndian.Uint16(recBuf[base+16 : base+18])
		nb := nameArena[off : off+uint32(ln)]
		return unsafe.String(unsafe.SliceData(nb), len(nb))
	})

	srcBytes := table.marshal()
	extBytes := encodeStringTable(b.exts)

	dirTableBuf := make([]byte, len(dirRecs)*dzn2DirRecBytes)
	for i, d := range dirRecs {
		off := i * dzn2DirRecBytes
		binary.LittleEndian.PutUint32(dirTableBuf[off+0:off+4], uint32(d.parentIdx))
		binary.LittleEndian.PutUint32(dirTableBuf[off+4:off+8], d.segOff)
		binary.LittleEndian.PutUint16(dirTableBuf[off+8:off+10], d.segLen)
		binary.LittleEndian.PutUint16(dirTableBuf[off+10:off+12], d.flags)
	}
	dirRecs = nil

	largeBuf := make([]byte, len(largeSizes)*8)
	for i, sz := range largeSizes {
		binary.LittleEndian.PutUint64(largeBuf[i*8:(i+1)*8], uint64(sz))
	}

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
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(n))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(dirTableBuf)/dzn2DirRecBytes))
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(len(table.ids)))
	binary.LittleEndian.PutUint32(hdr[20:24], uint32(len(b.exts)))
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

	// Single streaming pass: write sections through a 256 KiB buffered writer + SHA-256 hasher
	// simultaneously so we never re-read the freshly written shard from disk (v0.1.6).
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

// lowerBoundPath returns the first path >= key. DZN2 records are sorted by raw
// native path. Both ends of a prefix range must be found by binary search.
func (m *MappedNameIndex) lowerBoundPath(key []byte, lo, hi uint32, scratch []byte) uint32 {
	for lo < hi {
		mid := lo + (hi-lo)/2
		p := m.NativePathInto(mid, scratch)
		if bytes.Compare(p, key) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// FindByNativePath falls back to comparing direct children only. A miss in C:\
// must never reconstruct the paths of every file on the volume.
func (m *MappedNameIndex) FindByNativePath(target string, caseSensitive bool, scratch []byte) (uint32, bool) {
	if m == nil || m.Count() == 0 || target == "" {
		return 0, false
	}
	n := uint32(m.Count())
	id := m.lowerBoundPath([]byte(target), 0, n, scratch)
	if id < n && string(m.NativePathInto(id, scratch)) == target {
		return id, true
	}
	if caseSensitive {
		return 0, false
	}
	parent := filepath.Dir(target)
	prefix := directoryPrefix(parent)
	start, end := m.FindPrefixRange(parent, scratch)
	if start == end {
		return 0, false
	}
	sep := prefix[len(prefix)-1]
	var upper []byte
	for i := start; i < end; {
		p := m.NativePathInto(i, scratch)
		if len(p) < len(prefix) {
			break
		}
		if k := bytes.IndexByte(p[len(prefix):], sep); k >= 0 {
			// Skip the whole nested directory in a single jump. Keep the key
			// separate because the binary search reuses scratch.
			upper = append(upper[:0], p[:len(prefix)+k+1]...)
			upper[len(upper)-1]++
			i = m.lowerBoundPath(upper, i+1, end, scratch)
			continue
		}
		if strings.EqualFold(unsafe.String(unsafe.SliceData(p), len(p)), target) {
			return i, true
		}
		i++
	}
	return 0, false
}

// Linux permits literal backslashes, including as the last character of
// a directory. Use the root to determine the separator, not the leaf name.
func nativeSeparator(path string) byte {
	if strings.HasPrefix(path, "\\") || len(path) >= 2 && path[1] == ':' && path[0] != '/' {
		return '\\'
	}
	return '/'
}

func directoryPrefix(dir string) string {
	sep := nativeSeparator(dir)
	if len(dir) > 0 && dir[len(dir)-1] == sep {
		return dir
	}
	return dir + string(sep)
}

// FindPrefixRange returns the half-open interval of descendants, excluding the
// directory itself. The final separator is ASCII, so its successor is exact.
func (m *MappedNameIndex) FindPrefixRange(dirPath string, scratch []byte) (start, end uint32) {
	if m == nil || m.Count() == 0 || dirPath == "" {
		return 0, 0
	}
	pb := []byte(directoryPrefix(dirPath))
	n := uint32(m.Count())
	start = m.lowerBoundPath(pb, 0, n, scratch)
	pb[len(pb)-1]++
	return start, m.lowerBoundPath(pb, start, n, scratch)
}
