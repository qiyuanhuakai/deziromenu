package core

import (
	"encoding/binary"
	"sort"
)

// DZN2 keeps 36-byte documents. Device runs occupy the gap between header
// and source table, which older readers skip via srcOff. A single filesystem
// costs 16 bytes per shard. An old shard has no gap and no device information.
type deviceRuns []byte

func (r *deviceRuns) add(doc int, dev uint64) {
	b := *r
	if len(b) == 0 {
		if dev == 0 {
			return
		}
		b = append(b, "DEV1"...)
	} else if binary.LittleEndian.Uint64(b[len(b)-8:]) == dev {
		return
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(doc))
	*r = binary.LittleEndian.AppendUint64(b, dev)
}
func (r deviceRuns) valid(count int) bool {
	if len(r) == 0 {
		return true
	}
	if len(r) < 16 || (len(r)-4)%12 != 0 || string(r[:4]) != "DEV1" {
		return false
	}
	last := -1
	for off := 4; off < len(r); off += 12 {
		start := int(binary.LittleEndian.Uint32(r[off:]))
		if start <= last || start >= count {
			return false
		}
		last = start
	}
	return true
}
func (m *MappedNameIndex) DeviceID(doc uint32) uint64 {
	r := m.devices
	if len(r) == 0 {
		return 0
	}
	i := sort.Search((len(r)-4)/12, func(i int) bool {
		return binary.LittleEndian.Uint32(r[4+12*i:]) > doc
	})
	if i == 0 {
		return 0
	}
	return binary.LittleEndian.Uint64(r[8+12*(i-1):])
}

// Device index zero means "unknown" in compacted legacy entries. Use the
// existing padding word of CompactWalkRecord to avoid a per-file allocation.
func (b *CompactWalkBuilder) internDevice(dev uint64) uint16 {
	if dev == 0 {
		return 0
	}
	if idx, ok := b.deviceMap[dev]; ok {
		return idx
	}
	if len(b.devices) >= 65535 {
		b.deviceOverflow = true
		return 0
	}
	b.devices = append(b.devices, dev)
	if b.deviceMap == nil {
		b.deviceMap = make(map[uint64]uint16)
	}
	idx := uint16(len(b.devices))
	b.deviceMap[dev] = idx
	return idx
}
func (b *CompactWalkBuilder) device(idx uint16) uint64 {
	if idx == 0 {
		return 0
	}
	return b.devices[idx-1]
}
