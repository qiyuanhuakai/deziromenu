package core

import (
	"encoding/binary"
	"slices"
	"sort"
	"strings"
	"unsafe"
)

// TrigramIndex is a seekfs-derived compressed trigram inverted index.
// Postings are stored as sorted delta-varint encoded uint32 document/entry IDs
// to minimize memory and disk footprint (Spec §1.2, §15.2).
//
// Attribution: inspired by seekfs v1.12.1 (MIT License) trigram_index.go,
// adapted for cross-platform UTF-8/Unicode case-folded match keys without
// mutating real native file paths.
type TrigramIndex struct {
	postings map[uint32][]byte
	counts   map[uint32]int
	maxDocID uint32
}

// NewTrigramIndex allocates an empty TrigramIndex.
func NewTrigramIndex() *TrigramIndex {
	return &TrigramIndex{
		postings: make(map[uint32][]byte),
		counts:   make(map[uint32]int),
	}
}

// ExtractByteTrigrams extracts unique 3-byte grams from the lowercase-folded UTF-8 representation of s.
// Note: for ASCII and multi-byte UTF-8 (including CJK where 1 CJK rune is 3 UTF-8 bytes),
// 3-byte grams work across scripts; for 1-2 ASCII chars or 1 CJK char requiring special handling,
// callers check len(grams) and fall back to bounded verification (Spec TXT-004).
func ExtractByteTrigrams(folded string) []uint32 {
	b := []byte(folded)
	if len(b) < 3 {
		return nil
	}
	// Most large text documents repeat a small vocabulary. Avoid allocating
	// one hash bucket and one output slot per byte of a multi-MiB file.
	hint := min(len(b)-2, 4096)
	seen := make(map[uint32]struct{}, hint)
	out := make([]uint32, 0, hint)
	for i := 0; i+3 <= len(b); i++ {
		g := uint32(b[i])<<16 | uint32(b[i+1])<<8 | uint32(b[i+2])
		if _, ok := seen[g]; !ok {
			seen[g] = struct{}{}
			out = append(out, g)
		}
	}
	return out
}

// FoldMatchKey folds Unicode case ONLY for search matching keys.
// Real native paths and identities are NEVER replaced by this output (Spec QRY-001, §12.2).
func FoldMatchKey(s string) string {
	return strings.ToLower(s)
}

// TrigramBuilder builds a compact compressed TrigramIndex in bounded passes.
type TrigramBuilder struct {
	raw map[uint32][]uint32
	max uint32
}

// NewTrigramBuilder creates a new builder.
func NewTrigramBuilder() *TrigramBuilder {
	return &TrigramBuilder{
		raw: make(map[uint32][]uint32),
	}
}

// Add indexes foldedText under docID (must be added in monotonically non-decreasing docID order for best speed).
func (b *TrigramBuilder) Add(docID uint32, foldedText string) {
	if docID > b.max {
		b.max = docID
	}
	grams := ExtractByteTrigrams(foldedText)
	for _, g := range grams {
		list := b.raw[g]
		if len(list) == 0 || list[len(list)-1] != docID {
			b.raw[g] = append(list, docID)
		}
	}
}

// Build compresses all posting lists using delta-varint encoding.
func (b *TrigramBuilder) Build() *TrigramIndex {
	ti := &TrigramIndex{
		postings: make(map[uint32][]byte, len(b.raw)),
		counts:   make(map[uint32]int, len(b.raw)),
		maxDocID: b.max,
	}
	for g, ids := range b.raw {
		if !sort.SliceIsSorted(ids, func(i, j int) bool { return ids[i] < ids[j] }) {
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		}
		ti.postings[g] = EncodeDeltaVarints(ids)
		ti.counts[g] = len(ids)
	}
	return ti
}

// foldNameInto folds s into dst without heap allocations for ASCII filenames (the common case).
func foldNameInto(s string, dst []byte) []byte {
	dst = dst[:0]
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return append(dst, strings.ToLower(s)...)
		}
	}
	if cap(dst) < len(s) {
		dst = make([]byte, len(s))
	} else {
		dst = dst[:len(s)]
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst[i] = c
	}
	return dst
}

// extractUniqueTrigramsInto appends deduplicated 3-byte grams from folded into dst with zero map allocations.
func extractUniqueTrigramsInto(folded []byte, dst []uint32) []uint32 {
	dst = dst[:0]
	if len(folded) < 3 {
		return dst
	}
	nGrams := len(folded) - 2
	if nGrams <= 32 {
		// Fast linear dedup on tiny filenames: zero allocations and cache-hot.
		for i := 0; i < nGrams; i++ {
			g := uint32(folded[i])<<16 | uint32(folded[i+1])<<8 | uint32(folded[i+2])
			dup := false
			for _, prev := range dst {
				if prev == g {
					dup = true
					break
				}
			}
			if !dup {
				dst = append(dst, g)
			}
		}
		return dst
	}
	for i := 0; i < nGrams; i++ {
		dst = append(dst, uint32(folded[i])<<16|uint32(folded[i+1])<<8|uint32(folded[i+2]))
	}
	slices.Sort(dst)
	return slices.Compact(dst)
}

// BuildSerializedTrigramsFlat constructs a wire-identical "DZTG" binary trigram section directly
// using a 2-pass flat counting-sort slab (v0.1.5):
//   - Pass 1: count postings per trigram in a pointer-free map[uint32]uint32 (zero per-file map allocs).
//   - Pass 2: fill ONE single flat []uint32 slab in ascending docID order (already sorted!).
//   - Encode directly to a single "DZTG" []byte buffer without allocating TrigramIndex or fragmented slices.
func BuildSerializedTrigramsFlat(count int, getName func(docID uint32) string) []byte {
	if count <= 0 {
		buf := make([]byte, 16)
		copy(buf[0:4], "DZTG")
		binary.LittleEndian.PutUint32(buf[4:8], 1)
		return buf
	}

	gramCounts := make(map[uint32]uint32, min(count*2, 65536))
	foldBuf := make([]byte, 0, 128)
	gramBuf := make([]uint32, 0, 128)

	// Pass 1: count unique trigrams per docID.
	for i := 0; i < count; i++ {
		foldBuf = foldNameInto(getName(uint32(i)), foldBuf)
		gramBuf = extractUniqueTrigramsInto(foldBuf, gramBuf)
		for _, g := range gramBuf {
			gramCounts[g]++
		}
	}

	numGrams := len(gramCounts)
	if numGrams == 0 {
		buf := make([]byte, 16)
		copy(buf[0:4], "DZTG")
		binary.LittleEndian.PutUint32(buf[4:8], 1)
		binary.LittleEndian.PutUint32(buf[12:16], uint32(count-1))
		return buf
	}

	grams := make([]uint32, 0, numGrams)
	for g := range gramCounts {
		grams = append(grams, g)
	}
	slices.Sort(grams)

	gramToSlot := make(map[uint32]uint32, numGrams)
	offsets := make([]uint32, numGrams+1)
	cursors := make([]uint32, numGrams)
	var totalPostings uint64
	for i, g := range grams {
		gramToSlot[g] = uint32(i)
		offsets[i] = uint32(totalPostings)
		cursors[i] = uint32(totalPostings)
		totalPostings += uint64(gramCounts[g])
	}
	offsets[numGrams] = uint32(totalPostings)
	gramCounts = nil

	// Pass 2: scatter docIDs into ONE contiguous pointer-free uint32 slab (strictly ascending!).
	slab := make([]uint32, totalPostings)
	for i := 0; i < count; i++ {
		docID := uint32(i)
		foldBuf = foldNameInto(getName(docID), foldBuf)
		gramBuf = extractUniqueTrigramsInto(foldBuf, gramBuf)
		for _, g := range gramBuf {
			slot := gramToSlot[g]
			pos := cursors[slot]
			slab[pos] = docID
			cursors[slot] = pos + 1
		}
	}
	gramToSlot = nil
	cursors = nil

	// Direct single-buffer "DZTG" serialization.
	const headerSize = 16
	tableSize := numGrams * 20
	estBlob := int(totalPostings) * 2
	if estBlob < 64 {
		estBlob = 64
	}
	out := make([]byte, headerSize+tableSize, headerSize+tableSize+estBlob)
	copy(out[0:4], "DZTG")
	binary.LittleEndian.PutUint32(out[4:8], 1)
	binary.LittleEndian.PutUint32(out[8:12], uint32(numGrams))
	binary.LittleEndian.PutUint32(out[12:16], uint32(count-1))

	blobStart := headerSize + tableSize
	var tmp [binary.MaxVarintLen64]byte
	for i, g := range grams {
		start := offsets[i]
		end := offsets[i+1]
		dataOff := uint64(len(out) - blobStart)

		var prev uint32
		for idx := start; idx < end; idx++ {
			id := slab[idx]
			var delta uint64
			if idx == start {
				delta = uint64(id)
			} else {
				delta = uint64(id - prev)
			}
			n := binary.PutUvarint(tmp[:], delta)
			out = append(out, tmp[:n]...)
			prev = id
		}
		dataLen := uint32(len(out) - blobStart - int(dataOff))

		off := headerSize + i*20
		binary.LittleEndian.PutUint32(out[off:off+4], g)
		binary.LittleEndian.PutUint32(out[off+4:off+8], end-start)
		binary.LittleEndian.PutUint64(out[off+8:off+16], dataOff)
		binary.LittleEndian.PutUint32(out[off+16:off+20], dataLen)
	}
	_ = unsafe.Sizeof(uint32(0))
	return out
}

// EncodeDeltaVarints encodes a sorted ascending slice of uint32 IDs into delta-varints.
func EncodeDeltaVarints(ids []uint32) []byte {
	if len(ids) == 0 {
		return nil
	}
	buf := make([]byte, 0, len(ids)*2)
	var tmp [binary.MaxVarintLen64]byte
	var prev uint32
	for i, id := range ids {
		var delta uint64
		if i == 0 {
			delta = uint64(id)
		} else {
			if id == prev {
				continue
			}
			delta = uint64(id - prev)
		}
		n := binary.PutUvarint(tmp[:], delta)
		buf = append(buf, tmp[:n]...)
		prev = id
	}
	return buf
}

// DecodeDeltaVarints decodes a delta-varint posting slice back to sorted uint32 IDs.
func DecodeDeltaVarints(data []byte) []uint32 {
	if len(data) == 0 {
		return nil
	}
	out := make([]uint32, 0, len(data)/2+1)
	var prev uint32
	first := true
	for len(data) > 0 {
		v, n := binary.Uvarint(data)
		if n <= 0 {
			break
		}
		data = data[n:]
		var id uint32
		if first {
			id = uint32(v)
			first = false
		} else {
			id = prev + uint32(v)
		}
		out = append(out, id)
		prev = id
	}
	return out
}

// Query returns sorted candidate docIDs matching all trigrams of foldedTerm.
// Returns (candidates, usedIndex). If foldedTerm has <3 UTF-8 bytes, usedIndex is false and caller must scan.
func (ti *TrigramIndex) Query(foldedTerm string) ([]uint32, bool) {
	if ti == nil {
		return nil, false
	}
	grams := ExtractByteTrigrams(foldedTerm)
	if len(grams) == 0 {
		return nil, false
	}
	// Sort grams by rarest posting list first (seekfs selectivity optimization).
	type gramInfo struct {
		gram  uint32
		count int
	}
	ordered := make([]gramInfo, 0, len(grams))
	for _, g := range grams {
		cnt := ti.counts[g]
		if cnt == 0 {
			return nil, true
		}
		ordered = append(ordered, gramInfo{gram: g, count: cnt})
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].count < ordered[j].count })

	cur := DecodeDeltaVarints(ti.postings[ordered[0].gram])
	for i := 1; i < len(ordered) && len(cur) > 0; i++ {
		next := DecodeDeltaVarints(ti.postings[ordered[i].gram])
		cur = IntersectSortedUint32(cur, next)
	}
	return cur, true
}

// IntersectSortedUint32 intersects two sorted ascending uint32 slices.
func IntersectSortedUint32(a, b []uint32) []uint32 {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	out := make([]uint32, 0, min(len(a), len(b)))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return out
}

// UnionSortedUint32 merges two sorted ascending uint32 slices without duplicates.
func UnionSortedUint32(a, b []uint32) []uint32 {
	if len(a) == 0 {
		return append([]uint32(nil), b...)
	}
	if len(b) == 0 {
		return append([]uint32(nil), a...)
	}
	out := make([]uint32, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			out = append(out, a[i])
			i++
		} else {
			out = append(out, b[j])
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}

// Serialize encodes the TrigramIndex into a compact binary buffer suitable for mmap-backed shard files.
// Layout:
//
//	[4] magic "DZTG"
//	[4] version (1)
//	[4] gramCount
//	[4] maxDocID
//	For each sorted gram:
//	  [4] gram
//	  [4] count
//	  [8] dataOffset (relative to start of posting data blob)
//	  [4] dataLen
//	[blob] concatenated delta-varint postings
func (ti *TrigramIndex) Serialize() []byte {
	if ti == nil || len(ti.postings) == 0 {
		buf := make([]byte, 16)
		copy(buf[0:4], "DZTG")
		binary.LittleEndian.PutUint32(buf[4:8], 1)
		return buf
	}
	grams := make([]uint32, 0, len(ti.postings))
	totalData := 0
	for g, d := range ti.postings {
		grams = append(grams, g)
		totalData += len(d)
	}
	sort.Slice(grams, func(i, j int) bool { return grams[i] < grams[j] })

	headerSize := 16
	tableSize := len(grams) * 20
	out := make([]byte, headerSize+tableSize+totalData)
	copy(out[0:4], "DZTG")
	binary.LittleEndian.PutUint32(out[4:8], 1)
	binary.LittleEndian.PutUint32(out[8:12], uint32(len(grams)))
	binary.LittleEndian.PutUint32(out[12:16], ti.maxDocID)

	blobStart := headerSize + tableSize
	var dataOff uint64
	for i, g := range grams {
		d := ti.postings[g]
		off := headerSize + i*20
		binary.LittleEndian.PutUint32(out[off:off+4], g)
		binary.LittleEndian.PutUint32(out[off+4:off+8], uint32(ti.counts[g]))
		binary.LittleEndian.PutUint64(out[off+8:off+16], dataOff)
		binary.LittleEndian.PutUint32(out[off+16:off+20], uint32(len(d)))
		copy(out[blobStart+int(dataOff):], d)
		dataOff += uint64(len(d))
	}
	return out
}

// MappedTrigramView queries a serialized TrigramIndex directly inside an mmap-backed byte slice
// with zero heap copy of posting lists (Spec PORT-004, §15.2).
type MappedTrigramView struct {
	data      []byte
	gramCount int
	maxDocID  uint32
	blobStart int
}

// OpenMappedTrigramView validates and wraps a serialized trigram section inside mapped memory.
func OpenMappedTrigramView(data []byte) (*MappedTrigramView, error) {
	if len(data) < 16 || string(data[0:4]) != "DZTG" {
		return nil, ErrCorruptIndex
	}
	ver := binary.LittleEndian.Uint32(data[4:8])
	if ver != 1 {
		return nil, ErrIncompatibleIndexFormat
	}
	gramCount := int(binary.LittleEndian.Uint32(data[8:12]))
	maxDocID := binary.LittleEndian.Uint32(data[12:16])
	blobStart := 16 + gramCount*20
	if blobStart < 16 || blobStart > len(data) {
		return nil, ErrCorruptIndex
	}
	return &MappedTrigramView{
		data:      data,
		gramCount: gramCount,
		maxDocID:  maxDocID,
		blobStart: blobStart,
	}, nil
}

func (v *MappedTrigramView) lookup(gram uint32) (count int, raw []byte, ok bool) {
	if v == nil || v.gramCount == 0 {
		return 0, nil, false
	}
	lo, hi := 0, v.gramCount-1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		off := 16 + mid*20
		g := binary.LittleEndian.Uint32(v.data[off : off+4])
		if g == gram {
			cnt := int(binary.LittleEndian.Uint32(v.data[off+4 : off+8]))
			dataOff := binary.LittleEndian.Uint64(v.data[off+8 : off+16])
			dataLen := binary.LittleEndian.Uint32(v.data[off+16 : off+20])
			start := v.blobStart + int(dataOff)
			end := start + int(dataLen)
			if start < v.blobStart || end > len(v.data) || end < start {
				return 0, nil, false
			}
			return cnt, v.data[start:end], true
		}
		if g < gram {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return 0, nil, false
}

// Query intersects postings directly from the memory-mapped trigram section.
func (v *MappedTrigramView) Query(foldedTerm string) ([]uint32, bool) {
	if v == nil {
		return nil, false
	}
	grams := ExtractByteTrigrams(foldedTerm)
	if len(grams) == 0 {
		return nil, false
	}
	type item struct {
		count int
		raw   []byte
	}
	items := make([]item, 0, len(grams))
	for _, g := range grams {
		cnt, raw, ok := v.lookup(g)
		if !ok || cnt == 0 {
			return nil, true
		}
		items = append(items, item{count: cnt, raw: raw})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].count < items[j].count })
	cur := DecodeDeltaVarints(items[0].raw)
	for i := 1; i < len(items) && len(cur) > 0; i++ {
		next := DecodeDeltaVarints(items[i].raw)
		cur = IntersectSortedUint32(cur, next)
	}
	return cur, true
}
