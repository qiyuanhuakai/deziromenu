package core

import (
	"encoding/binary"
	"math/bits"
	"slices"
)

// The 36-byte DZN2 record reserves four bytes for membership. Keep the
// original bit mask for <=32 sources. For larger libraries use the same word
// as a reference into a small shard-local dictionary, shared by all files
// with the same memberships. Code zero always means no memberships.
type sourceTable struct {
	ids   []string
	code  map[string]uint32
	sets  [][]string
	extra map[string]uint32
}

func makeSourceTable(sorted []string) *sourceTable {
	t := &sourceTable{ids: sorted, code: make(map[string]uint32, len(sorted))}
	if len(sorted) > 32 {
		t.sets = [][]string{nil}
		t.extra = make(map[string]uint32)
	}
	for i, id := range sorted {
		if t.sets == nil {
			t.code[id] = 1 << uint(i)
		} else {
			t.code[id] = uint32(len(t.sets))
			t.sets = append(t.sets, sorted[i:i+1:i+1])
		}
	}
	return t
}

func (t *sourceTable) encode(ids []string, skip string) uint32 {
	if t.sets == nil {
		var mask uint32
		for _, id := range ids {
			if id != skip {
				mask |= t.code[id]
			}
		}
		return mask
	}
	if len(ids) == 1 && ids[0] != skip {
		return t.code[ids[0]]
	}
	var scratch [8]uint32
	idx := scratch[:0]
	for _, id := range ids {
		if i := t.code[id]; i != 0 && id != skip {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return 0
	}
	slices.Sort(idx)
	idx = slices.Compact(idx)
	if len(idx) == 1 {
		return idx[0]
	}
	var buf [32]byte
	key := buf[:0]
	for _, i := range idx {
		key = binary.LittleEndian.AppendUint32(key, i)
	}
	if n, ok := t.extra[string(key)]; ok {
		return n
	}
	group := make([]string, len(idx))
	for j, i := range idx {
		group[j] = t.ids[i-1]
	}
	n := uint32(len(t.sets))
	t.extra[string(key)] = n
	t.sets = append(t.sets, group)
	return n
}

func (t *sourceTable) union(a, b uint32) uint32 {
	if t.sets == nil {
		return a | b
	}
	if a == b || b == 0 {
		return a
	}
	if a == 0 {
		return b
	}
	return t.encode(append(slices.Clone(t.sets[a]), t.sets[b]...), "")
}

func (t *sourceTable) remap(m *MappedNameIndex, skip string) func(uint32) uint32 {
	if m == nil {
		return nil
	}
	if m.sets != nil {
		table := make([]uint32, len(m.sets))
		for i, set := range m.sets {
			table[i] = t.encode(set, skip)
		}
		return func(old uint32) uint32 {
			if int(old) >= len(table) {
				return 0
			}
			return table[old]
		}
	}
	var table [32]uint32
	for i, id := range m.sources[:min(32, len(m.sources))] {
		if id != skip {
			table[i] = t.code[id]
		}
	}
	return func(old uint32) uint32 {
		var next uint32
		for old != 0 {
			next = t.union(next, table[bits.TrailingZeros32(old)])
			old &= old - 1
		}
		return next
	}
}

func (t *sourceTable) marshal() []byte {
	buf := encodeStringTable(t.ids)
	// The first 1+len(ids) groups are implicit (empty and singletons).
	for i := len(t.ids) + 1; i < len(t.sets); i++ {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(t.sets[i])))
		for _, id := range t.sets[i] {
			buf = binary.LittleEndian.AppendUint32(buf, t.code[id])
		}
	}
	return buf
}

// Header word 28 is zero on all old shards. Decode those as masks even if
// their old writer listed >32 sources. The background walk recovers any
// unrepresentable (and therefore missing) sources on the first restart.
func decodeSourceSets(buf []byte, ids []string, count int) ([][]string, error) {
	if count == 0 {
		return nil, nil
	}
	if len(ids) <= 32 || count < len(ids)+1 {
		return nil, ErrCorruptIndex
	}
	for _, id := range ids {
		buf = buf[len(id)+2:]
	}
	if count-len(ids)-1 > len(buf)/12 {
		return nil, ErrCorruptIndex
	}
	sets := make([][]string, count)
	for i := range ids {
		sets[i+1] = ids[i : i+1 : i+1]
	}
	for i := len(ids) + 1; i < count; i++ {
		if len(buf) < 4 {
			return nil, ErrCorruptIndex
		}
		n := int(binary.LittleEndian.Uint32(buf))
		buf = buf[4:]
		if n < 2 || n > len(ids) || n > len(buf)/4 {
			return nil, ErrCorruptIndex
		}
		sets[i] = make([]string, n)
		prev := 0
		for j := range sets[i] {
			ref := int(binary.LittleEndian.Uint32(buf))
			buf = buf[4:]
			if ref <= prev || ref > len(ids) {
				return nil, ErrCorruptIndex
			}
			sets[i][j] = ids[ref-1]
			prev = ref
		}
	}
	if len(buf) != 0 {
		return nil, ErrCorruptIndex
	}
	return sets, nil
}

// Compile once per scan, not once per record.
func sourceFilter(ids []string, sets [][]string, id string) func(uint32) bool {
	i := slices.Index(ids, id)
	if i < 0 {
		return nil
	}
	if sets == nil {
		if i >= 32 {
			return nil
		}
		bit := uint32(1) << uint(i)
		return func(mask uint32) bool { return mask&bit != 0 }
	}
	ok := make([]bool, len(sets))
	for j, set := range sets {
		ok[j] = slices.Contains(set, id)
	}
	return func(code uint32) bool { return int(code) < len(ok) && ok[code] }
}

func (m *MappedNameIndex) sourceFilter(id string) func(uint32) bool {
	if m == nil {
		return nil
	}
	return sourceFilter(m.sources, m.sets, id)
}
