package ntfshelper

import (
	"encoding/binary"
	"fmt"
	"unicode/utf16"
)

// Win32 NTFS USN reason bitflags (platform-independent constants so pure parser tests run on both Windows & Linux).
const (
	USNReasonDataOverwrite       uint32 = 0x00000001
	USNReasonDataExtend          uint32 = 0x00000002
	USNReasonDataTruncation      uint32 = 0x00000004
	USNReasonFileCreate          uint32 = 0x00000100
	USNReasonFileDelete          uint32 = 0x00000200
	USNReasonSecurityChange      uint32 = 0x00000800
	USNReasonRenameOldName       uint32 = 0x00001000
	USNReasonRenameNewName       uint32 = 0x00002000
	USNReasonBasicInfoChange     uint32 = 0x00008000
	USNReasonReparsePointChange  uint32 = 0x00100000
	USNReasonClose               uint32 = 0x80000000

	WinAttrDirectory          uint32 = 0x00000010
	WinAttrReparsePoint       uint32 = 0x00000400
	WinAttrOffline            uint32 = 0x00001000
	WinAttrRecallOnOpen       uint32 = 0x00040000
	WinAttrRecallOnDataAccess uint32 = 0x00400000

	// FILETIME (1601-01-01) to Unix epoch (1970-01-01) in 100ns ticks.
	filetimeToUnix100ns = 116444736000000000
)

// RawUSNRecord is a decoded USN_RECORD_V2 entry.
type RawUSNRecord struct {
	FRN             uint64 // Low 48-bit file record number
	Sequence        uint16 // High 16-bit NTFS reuse sequence number
	ParentFRN       uint64 // Low 48-bit parent record number
	ParentSequence  uint16 // High 16-bit parent sequence number
	USN             int64
	TimestampUnixNS int64
	Reason          uint32
	FileAttributes  uint32
	FileName        string
}

// JournalInfo mirrors Win32 USN_JOURNAL_DATA_V0 for checkpoint validation.
type JournalInfo struct {
	JournalID      uint64
	FirstUSN       int64
	NextUSN        int64
	LowestValidUSN int64
	MaxUSN         int64
}

// SplitFRN splits a 64-bit NTFS file reference number into its 48-bit base FRN and 16-bit sequence number.
func SplitFRN(full uint64) (frn uint64, seq uint16) {
	return full & 0x0000FFFFFFFFFFFF, uint16(full >> 48)
}

// FiletimeToUnixNano converts a Windows FILETIME (100ns ticks since 1601) to Unix nanoseconds.
func FiletimeToUnixNano(ft uint64) int64 {
	if ft == 0 || ft < filetimeToUnix100ns {
		return 0
	}
	return int64(ft-filetimeToUnix100ns) * 100
}

// ValidateJournalCheckpoint verifies whether a saved (journalID, startUSN) can be replayed cleanly
// or requires a full root resync (journal reset, wrap/truncation gap, or out-of-range USN; Spec IDX-005).
func ValidateJournalCheckpoint(savedJournalID uint64, startUSN int64, live JournalInfo) (resyncRequired bool, reason string) {
	if savedJournalID == 0 {
		return true, "missing saved journal ID; resync required"
	}
	if savedJournalID != live.JournalID {
		return true, fmt.Sprintf("USN journal reset (saved id=%d, live id=%d)", savedJournalID, live.JournalID)
	}
	minValid := live.FirstUSN
	if live.LowestValidUSN > minValid {
		minValid = live.LowestValidUSN
	}
	if startUSN < minValid {
		return true, fmt.Sprintf("USN journal gap/truncation (checkpoint=%d < lowest_valid=%d)", startUSN, minValid)
	}
	if startUSN > live.NextUSN {
		return true, fmt.Sprintf("USN checkpoint ahead of journal (checkpoint=%d > next=%d)", startUSN, live.NextUSN)
	}
	return false, ""
}

// ParseUSNBuffer parses a raw buffer returned by FSCTL_ENUM_USN_DATA or FSCTL_READ_USN_JOURNAL.
// Both IOCTLs prepend an 8-byte next-USN/cursor int64 at offset 0 followed by packed USN_RECORD_V2 entries.
func ParseUSNBuffer(buf []byte, hasNextCursorPrefix bool) (nextCursor int64, records []RawUSNRecord, err error) {
	off := 0
	if hasNextCursorPrefix {
		if len(buf) < 8 {
			return 0, nil, fmt.Errorf("ntfshelper: USN buffer shorter than 8-byte cursor prefix")
		}
		nextCursor = int64(binary.LittleEndian.Uint64(buf[0:8]))
		off = 8
	}

	for off+8 <= len(buf) {
		recLen := int(binary.LittleEndian.Uint32(buf[off : off+4]))
		if recLen == 0 {
			break
		}
		if recLen < 60 || off+recLen > len(buf) {
			break
		}
		majorVer := binary.LittleEndian.Uint16(buf[off+4 : off+6])
		if majorVer == 2 {
			fullFRN := binary.LittleEndian.Uint64(buf[off+8 : off+16])
			fullParent := binary.LittleEndian.Uint64(buf[off+16 : off+24])
			usn := int64(binary.LittleEndian.Uint64(buf[off+24 : off+32]))
			ts := binary.LittleEndian.Uint64(buf[off+32 : off+40])
			reason := binary.LittleEndian.Uint32(buf[off+40 : off+44])
			attrs := binary.LittleEndian.Uint32(buf[off+52 : off+56])
			nameLen := int(binary.LittleEndian.Uint16(buf[off+56 : off+58]))
			nameOff := int(binary.LittleEndian.Uint16(buf[off+58 : off+60]))

			if nameOff >= 60 && nameOff+nameLen <= recLen && nameLen%2 == 0 {
				nameBytes := buf[off+nameOff : off+nameOff+nameLen]
				u16 := make([]uint16, nameLen/2)
				for i := range u16 {
					u16[i] = binary.LittleEndian.Uint16(nameBytes[i*2 : i*2+2])
				}
				frn, seq := SplitFRN(fullFRN)
				pfrn, pseq := SplitFRN(fullParent)
				records = append(records, RawUSNRecord{
					FRN:             frn,
					Sequence:        seq,
					ParentFRN:       pfrn,
					ParentSequence:  pseq,
					USN:             usn,
					TimestampUnixNS: FiletimeToUnixNano(ts),
					Reason:          reason,
					FileAttributes:  attrs,
					FileName:        string(utf16.Decode(u16)),
				})
			}
		}
		off += recLen
	}
	return nextCursor, records, nil
}

// EncodeUSNRecordV2 serializes a RawUSNRecord into a valid Win32 USN_RECORD_V2 binary structure (for unit tests).
func EncodeUSNRecordV2(r RawUSNRecord) []byte {
	u16 := utf16.Encode([]rune(r.FileName))
	nameBytes := len(u16) * 2
	recLen := (60 + nameBytes + 7) &^ 7 // 8-byte aligned per Win32 spec
	buf := make([]byte, recLen)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(recLen))
	binary.LittleEndian.PutUint16(buf[4:6], 2) // MajorVersion = 2
	binary.LittleEndian.PutUint16(buf[6:8], 0)
	fullFRN := (uint64(r.Sequence) << 48) | (r.FRN & 0x0000FFFFFFFFFFFF)
	fullParent := (uint64(r.ParentSequence) << 48) | (r.ParentFRN & 0x0000FFFFFFFFFFFF)
	binary.LittleEndian.PutUint64(buf[8:16], fullFRN)
	binary.LittleEndian.PutUint64(buf[16:24], fullParent)
	binary.LittleEndian.PutUint64(buf[24:32], uint64(r.USN))
	if r.TimestampUnixNS > 0 {
		ft := uint64(r.TimestampUnixNS/100) + filetimeToUnix100ns
		binary.LittleEndian.PutUint64(buf[32:40], ft)
	}
	binary.LittleEndian.PutUint32(buf[40:44], r.Reason)
	binary.LittleEndian.PutUint32(buf[52:56], r.FileAttributes)
	binary.LittleEndian.PutUint16(buf[56:58], uint16(nameBytes))
	binary.LittleEndian.PutUint16(buf[58:60], 60)
	for i, c := range u16 {
		binary.LittleEndian.PutUint16(buf[60+i*2:60+i*2+2], c)
	}
	return buf
}

// ReplayOptions controls how raw USN records are converted into caller-authorized scoped MetadataRecords.
type ReplayOptions struct {
	RootFRN     uint64
	RootPath    string
	FRNCache    *BoundedFRNCache
	CanTraverse func(dirPath string) bool // Real caller-token directory enumerability check (AC-SEC-03)
}

// ReplayUSNRecords processes raw USN deltas with cross-directory rename pairing, reparse-point swap handling,
// and caller-token ACL revocation filtering (Spec IDX-005, AC-SEC-03).
// Out-of-scope and unauthorized records are NEVER emitted.
func ReplayUSNRecords(raws []RawUSNRecord, opts ReplayOptions) (out []MetadataRecord, resyncRequired bool, resyncReason string) {
	type oldRename struct {
		path      string
		underRoot bool
		isDir     bool
	}
	pendingRenames := make(map[uint64]oldRename)

	canTraverseAll := func(ancestors []string) bool {
		if opts.CanTraverse == nil {
			return true
		}
		for _, dir := range ancestors {
			if !opts.CanTraverse(dir) {
				return false
			}
		}
		return true
	}

	for _, r := range raws {
		isDir := r.FileAttributes&WinAttrDirectory != 0
		isReparse := r.FileAttributes&WinAttrReparsePoint != 0
		isOffline := r.FileAttributes&(WinAttrOffline|WinAttrRecallOnOpen|WinAttrRecallOnDataAccess) != 0

		// Handle RENAME_OLD_NAME first to capture source location before directory node updates.
		if r.Reason&USNReasonRenameOldName != 0 {
			oldPath, anc, under, hitRep, _ := opts.FRNCache.ResolvePathUnderRoot(r.ParentFRN, r.FileName, opts.RootFRN, opts.RootPath)
			allowed := under && !hitRep && canTraverseAll(anc)
			pendingRenames[r.FRN] = oldRename{path: oldPath, underRoot: allowed, isDir: isDir}
			if r.Reason == USNReasonRenameOldName {
				continue
			}
		}

		// Update bounded directory topology cache on directory create/rename/reparse/delete/security change.
		if isDir {
			if r.Reason&USNReasonSecurityChange != 0 {
				opts.FRNCache.InvalidateDirAuth(r.FRN)
			}
			if r.Reason&USNReasonFileDelete != 0 {
				opts.FRNCache.Delete(r.FRN)
			} else if r.Reason&(USNReasonFileCreate|USNReasonRenameNewName|USNReasonReparsePointChange) != 0 {
				opts.FRNCache.Put(DirNode{
					FRN:       r.FRN,
					ParentFRN: r.ParentFRN,
					Sequence:  r.Sequence,
					Name:      r.FileName,
					IsReparse: isReparse,
				})
			}
		}

		curPath, anc, under, hitRep, complete := opts.FRNCache.ResolvePathUnderRoot(r.ParentFRN, r.FileName, opts.RootFRN, opts.RootPath)
		if !complete && r.Reason&USNReasonRenameNewName != 0 {
			// Directory moved from an uncached ancestor: request bounded resync to avoid missing subtree!
			if prev, ok := pendingRenames[r.FRN]; ok && prev.underRoot {
				delete(pendingRenames, r.FRN)
				out = append(out, MetadataRecord{
					FRN:        r.FRN,
					ParentFRN:  r.ParentFRN,
					Sequence:   r.Sequence,
					Name:       r.FileName,
					NativePath: prev.path,
					IsDir:      isDir,
					ChangeKind: ChangeDeleted,
					USN:        r.USN,
				})
			}
			continue
		}

		// Handle RENAME_NEW_NAME (cross-directory move in/out/within root!).
		if r.Reason&USNReasonRenameNewName != 0 {
			prev, hadOld := pendingRenames[r.FRN]
			delete(pendingRenames, r.FRN)

			newAllowed := under && !hitRep && canTraverseAll(anc)
			switch {
			case hadOld && prev.underRoot && newAllowed:
				// Cross-directory or same-directory rename within authorized root.
				out = append(out, MetadataRecord{
					FRN:                r.FRN,
					ParentFRN:          r.ParentFRN,
					Sequence:           r.Sequence,
					Name:               r.FileName,
					NativePath:         curPath,
					OldNativePath:      prev.path,
					IsDir:              isDir,
					IsReparse:          isReparse,
					IsOffline:          isOffline,
					Attributes:         r.FileAttributes,
					ChangeTimeUnixNano: r.TimestampUnixNS,
					ChangeKind:         ChangeRenamed,
					USN:                r.USN,
				})
				if isDir {
					resyncRequired = true
					resyncReason = "directory renamed within root; subtree paths require refresh"
				}
			case hadOld && prev.underRoot && !newAllowed:
				// Moved OUT of authorized root (or into inaccessible/reparse subtree): emit deletion only!
				out = append(out, MetadataRecord{
					FRN:        r.FRN,
					ParentFRN:  r.ParentFRN,
					Sequence:   r.Sequence,
					Name:       r.FileName,
					NativePath: prev.path,
					IsDir:      isDir,
					ChangeKind: ChangeDeleted,
					USN:        r.USN,
				})
			case (!hadOld || !prev.underRoot) && newAllowed:
				// Moved INTO authorized root from outside!
				out = append(out, MetadataRecord{
					FRN:                r.FRN,
					ParentFRN:          r.ParentFRN,
					Sequence:           r.Sequence,
					Name:               r.FileName,
					NativePath:         curPath,
					IsDir:              isDir,
					IsReparse:          isReparse,
					IsOffline:          isOffline,
					Attributes:         r.FileAttributes,
					ChangeTimeUnixNano: r.TimestampUnixNS,
					ChangeKind:         ChangeCreated,
					USN:                r.USN,
				})
				if isDir && !isReparse {
					resyncRequired = true
					resyncReason = "directory moved into root from outside; subtree enumeration required"
				}
			}
			continue
		}

		// Outside root or behind reparse point: NEVER emit!
		if !under || hitRep {
			continue
		}

		// ACL change / revocation check (Spec IDX-005, AC-SEC-03).
		if r.Reason&USNReasonSecurityChange != 0 {
			dirToCheck := anc
			if isDir && !isReparse {
				dirToCheck = append(append([]string(nil), anc...), curPath)
			}
			if !canTraverseAll(dirToCheck) {
				out = append(out, MetadataRecord{
					FRN:        r.FRN,
					ParentFRN:  r.ParentFRN,
					Sequence:   r.Sequence,
					Name:       r.FileName,
					NativePath: curPath,
					IsDir:      isDir,
					ChangeKind: ChangeACLRevoked,
					USN:        r.USN,
				})
				if isDir {
					resyncRequired = true
					resyncReason = "directory ACL revoked; subtree pruning required"
				}
				continue
			}
		}

		// Reparse point replacement check (Spec IDX-005): record the reparse point itself and trigger subtree prune if dir became junction.
		if r.Reason&USNReasonReparsePointChange != 0 && isReparse {
			out = append(out, MetadataRecord{
				FRN:                r.FRN,
				ParentFRN:          r.ParentFRN,
				Sequence:           r.Sequence,
				Name:               r.FileName,
				NativePath:         curPath,
				IsDir:              isDir,
				IsReparse:          true,
				IsOffline:          isOffline,
				Attributes:         r.FileAttributes,
				ChangeTimeUnixNano: r.TimestampUnixNS,
				ChangeKind:         ChangeModified,
				USN:                r.USN,
			})
			if isDir {
				resyncRequired = true
				resyncReason = "directory converted to reparse point; stop following descendants"
			}
			continue
		}

		// Verify caller-token directory enumerability before emitting ANY metadata record (AC-SEC-03).
		if !canTraverseAll(anc) {
			continue
		}

		kind := ChangeModified
		if r.Reason&USNReasonFileDelete != 0 {
			kind = ChangeDeleted
		} else if r.Reason&USNReasonFileCreate != 0 {
			kind = ChangeCreated
		}

		out = append(out, MetadataRecord{
			FRN:                r.FRN,
			ParentFRN:          r.ParentFRN,
			Sequence:           r.Sequence,
			Name:               r.FileName,
			NativePath:         curPath,
			IsDir:              isDir,
			IsReparse:          isReparse,
			IsOffline:          isOffline,
			Attributes:         r.FileAttributes,
			ChangeTimeUnixNano: r.TimestampUnixNS,
			ChangeKind:         kind,
			USN:                r.USN,
		})
	}

	// Any unmatched RENAME_OLD_NAME that was inside root moved outside or was deleted.
	for frn, prev := range pendingRenames {
		if prev.underRoot {
			out = append(out, MetadataRecord{
				FRN:        frn,
				NativePath: prev.path,
				IsDir:      prev.isDir,
				ChangeKind: ChangeDeleted,
			})
		}
	}
	return out, resyncRequired, resyncReason
}
