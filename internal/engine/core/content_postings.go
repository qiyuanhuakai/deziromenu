package core

import (
	"encoding/binary"
	"sort"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Content document IDs are positions in a table ordered by opaque entry ID.
// A new document can shift many positions. Remap the previous mmap's posting
// lists, removing only deleted/replaced documents, then merge the additions.
// This requires neither source file reads nor retention of published text.
// The caller holds publishMu so the previous mapping cannot be retired here.
func mergeContentPostings(previous *Snapshot, docs []ContentRecord, pending map[string]string) (*TrigramIndex, error) {
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].Document.FileRef.OpaqueEntryID < docs[j].Document.FileRef.OpaqueEntryID
	})
	additions := NewTrigramBuilder()
	for i := range docs {
		docs[i].DocID = uint32(i)
		if txt := pending[docs[i].Document.FileRef.OpaqueEntryID]; txt != "" {
			additions.Add(uint32(i), txt)
		}
	}
	if previous == nil || previous.ContentTrigrams == nil || len(previous.ContentDocs) == 0 {
		return additions.Build(), nil
	}

	// 0 means deleted or re-extracted. Non-zero values are new ID + 1.
	remap := make([]uint32, len(previous.ContentDocs))
	for i, j := 0, 0; i < len(remap) && j < len(docs); i++ {
		oldID := previous.ContentDocs[i].Document.FileRef.OpaqueEntryID
		for j < len(docs) && docs[j].Document.FileRef.OpaqueEntryID < oldID {
			j++
		}
		if j == len(docs) {
			break
		}
		newDoc := &docs[j].Document
		if oldID != newDoc.FileRef.OpaqueEntryID {
			continue
		}
		if _, replaced := pending[oldID]; !replaced && (newDoc.Status == model.ContentStatusIndexed || newDoc.Status == model.ContentStatusTruncated) {
			remap[i] = uint32(j + 1)
		}
	}

	out := NewTrigramIndex()
	if len(docs) > 0 {
		out.maxDocID = uint32(len(docs) - 1)
	}
	base := previous.ContentTrigrams
	var list []uint32
	for i := 0; i < base.gramCount; i++ {
		off := 16 + i*20
		gram := binary.LittleEndian.Uint32(base.data[off:])
		_, raw, ok := base.lookup(gram)
		if !ok {
			return nil, ErrCorruptIndex
		}
		fresh := additions.raw[gram]
		delete(additions.raw, gram)
		list = list[:0]
		var old uint64
		for len(raw) > 0 {
			d, n := binary.Uvarint(raw)
			if n <= 0 || d >= uint64(len(remap)) || old+d >= uint64(len(remap)) {
				return nil, ErrCorruptIndex
			}
			raw = raw[n:]
			old += d
			if x := remap[old]; x > 0 {
				for len(fresh) > 0 && fresh[0] < x-1 {
					list = append(list, fresh[0])
					fresh = fresh[1:]
				}
				list = append(list, x-1)
			}
		}
		list = append(list, fresh...)
		if len(list) > 0 {
			out.postings[gram] = EncodeDeltaVarints(list)
			out.counts[gram] = len(list)
		}
	}
	for g, ids := range additions.raw {
		out.postings[g] = EncodeDeltaVarints(ids)
		out.counts[g] = len(ids)
	}
	return out, nil
}

// The budget is for the content shard. A large filename index or two
// snapshots sharing the same file must not block document extraction.
func (e *Engine) contentDiskUsage() int64 {
	e.snapMu.RLock()
	defer e.snapMu.RUnlock()
	if snap := e.currentSnap; snap != nil && snap.contentMap != nil {
		return snap.contentMap.Size()
	}
	return 0
}
