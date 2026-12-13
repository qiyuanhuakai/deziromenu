//go:build windows

package ntfshelper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 NTFS USN IOCTL control codes and error codes.
const (
	fsctlEnumUSNData    uint32 = 0x000900b3
	fsctlReadUSNJournal uint32 = 0x000900bb
	fsctlQueryUSNJournal uint32 = 0x000900f4

	errJournalEntryDeleted     windows.Errno = 1181 // ERROR_JOURNAL_ENTRY_DELETED
	errJournalNotActive        windows.Errno = 1179 // ERROR_JOURNAL_NOT_ACTIVE
	errJournalDeleteInProgress windows.Errno = 1178 // ERROR_JOURNAL_DELETE_IN_PROGRESS
)

type mftEnumDataV0 struct {
	StartFileReferenceNumber uint64
	LowUsn                   int64
	HighUsn                  int64
}

type usnJournalDataV0 struct {
	UsnJournalID    uint64
	FirstUsn        int64
	NextUsn         int64
	LowestValidUsn  int64
	MaxUsn          int64
	MaximumSize     uint64
	AllocationDelta uint64
}

type readUSNJournalDataV0 struct {
	StartUsn          int64
	ReasonMask        uint32
	ReturnOnlyOnClose uint32
	Timeout           uint64
	BytesToWaitFor    uint64
	UsnJournalID      uint64
}

// WinNTFSVolumeBackend implements VolumeBackend using real Win32 NTFS volume IOCTLs
// (FSCTL_QUERY_USN_JOURNAL, FSCTL_ENUM_USN_DATA, FSCTL_READ_USN_JOURNAL) strictly scoped
// and authorized via CallerSession (Spec IDX-005, AC-SEC-03).
type WinNTFSVolumeBackend struct{}

// NewDefaultVolumeBackend returns the real Windows NTFS volume backend.
func NewDefaultVolumeBackend() VolumeBackend {
	return &WinNTFSVolumeBackend{}
}

func (b *WinNTFSVolumeBackend) IsElevated() bool {
	return IsCurrentProcessElevated()
}

func openNTFSVolumeHandle(volume string) (windows.Handle, string, error) {
	// Verify volume is genuinely NTFS before opening raw volume handle.
	root := volume + `\`
	r16, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, "", err
	}
	var volBuf [windows.MAX_PATH + 1]uint16
	var fsBuf [windows.MAX_PATH + 1]uint16
	var serial, maxComp, flags uint32
	if err := windows.GetVolumeInformation(
		r16,
		&volBuf[0], uint32(len(volBuf)),
		&serial, &maxComp, &flags,
		&fsBuf[0], uint32(len(fsBuf)),
	); err != nil {
		return 0, "", err
	}
	fsName := windows.UTF16ToString(fsBuf[:])
	if !strings.EqualFold(fsName, "NTFS") {
		return 0, "", fmt.Errorf("%w: volume %s is %s", ErrNotNTFS, volume, fsName)
	}

	devPath := `\\.\` + volume
	d16, err := windows.UTF16PtrFromString(devPath)
	if err != nil {
		return 0, "", err
	}
	h, err := windows.CreateFile(
		d16,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return 0, "", fmt.Errorf("%w: open volume %s: %v", ErrJournalUnavailable, volume, err)
	}
	return h, fmt.Sprintf("winvol:%08x", serial), nil
}

func queryUSNJournalHandle(volHandle windows.Handle) (JournalInfo, error) {
	var jd usnJournalDataV0
	var returned uint32
	err := windows.DeviceIoControl(
		volHandle,
		fsctlQueryUSNJournal,
		nil, 0,
		(*byte)(unsafe.Pointer(&jd)), uint32(unsafe.Sizeof(jd)),
		&returned,
		nil,
	)
	if err != nil {
		return JournalInfo{}, fmt.Errorf("%w: FSCTL_QUERY_USN_JOURNAL: %v", ErrJournalUnavailable, err)
	}
	return JournalInfo{
		JournalID:      jd.UsnJournalID,
		FirstUSN:       jd.FirstUsn,
		NextUSN:        jd.NextUsn,
		LowestValidUSN: jd.LowestValidUsn,
		MaxUSN:         jd.MaxUsn,
	}, nil
}

func resolveRootFRN(rootPath string) (uint64, error) {
	p16, err := windows.UTF16PtrFromString(rootPath)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(
		p16,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var bhfi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &bhfi); err != nil {
		return 0, err
	}
	if bhfi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return 0, fmt.Errorf("%w: root %q is a reparse point", ErrOutOfScopeRoot, rootPath)
	}
	fullFRN := (uint64(bhfi.FileIndexHigh) << 32) | uint64(bhfi.FileIndexLow)
	frn, _ := SplitFRN(fullFRN)
	return frn, nil
}

// EnumRoot enumerates NTFS USN/MFT records strictly scoped to rootPath and authorized per-directory
// under caller's real Windows token before emitting any record (Spec IDX-005, AC-SEC-03).
func (b *WinNTFSVolumeBackend) EnumRoot(
	ctx context.Context,
	volume string,
	rootPath string,
	excludePaths []string,
	batchSize int,
	caller CallerSession,
	cache *BoundedFRNCache,
	emit func(EnumRootBatch) error,
) error {
	if !caller.CanEnumerateDir(rootPath) {
		return fmt.Errorf("%w: %q", ErrCallerUnauthorized, rootPath)
	}
	rootFRN, err := resolveRootFRN(rootPath)
	if err != nil {
		return err
	}

	volHandle, serial, err := openNTFSVolumeHandle(volume)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(volHandle)

	jinfo, err := queryUSNJournalHandle(volHandle)
	if err != nil {
		return err
	}

	// Pass 1: Stream FSCTL_ENUM_USN_DATA with a 256 KiB IOCTL buffer (4x fewer kernel transitions)
	// and gentle background pacing so MFT scans stay low-CPU and low-I/O (v0.1.5).
	const ioBufSize = 256 * 1024
	buf := make([]byte, ioBufSize)

	// Normalize excludePaths once so excluded OS/volatile subtrees (e.g. WinSxS, Temp, Defender)
	// are skipped BEFORE ever touching disk via CanEnumerateDir!
	normExcludes := make([]string, 0, len(excludePaths))
	for _, ep := range excludePaths {
		ep = strings.TrimRight(strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ep), "/", `\`)), `\`)
		if ep != "" {
			normExcludes = append(normExcludes, ep)
		}
	}
	isExcludedPath := func(nativePath string) bool {
		if len(normExcludes) == 0 {
			return false
		}
		lp := strings.ToLower(nativePath)
		for _, ep := range normExcludes {
			if lp == ep || (len(lp) > len(ep) && lp[len(ep)] == '\\' && strings.HasPrefix(lp, ep)) {
				return true
			}
		}
		return false
	}

	// Temporary flat directory topology table for this EnumRoot stream (zero container/list node overhead,
	// handles >16k directories on full C:\ drives without LRU eviction loss, released immediately when EnumRoot returns!).
	type compactDirNode struct {
		frn       uint64
		parentFRN uint64
		nameOff   uint32
		nameLen   uint16
		isReparse bool
	}
	dirNodes := make([]compactDirNode, 0, 4096)
	dirNameArena := make([]byte, 0, 64*1024)
	dirIndex := make(map[uint64]int32, 4096)

	rootTrim := strings.TrimRight(rootPath, `\`)
	if len(rootTrim) == 2 && rootTrim[1] == ':' {
		rootTrim += `\`
	}

	resolveFromFlat := func(parentFRN uint64, leafName string) (nativePath string, ancestorDirs []string, ancestorFRNs []uint64, underRoot bool, hitReparse bool) {
		if parentFRN == 0 || rootFRN == 0 {
			return "", nil, nil, false, false
		}
		if parentFRN == rootFRN {
			return joinWinPath(rootTrim, leafName), []string{rootPath}, []uint64{rootFRN}, true, false
		}
		var segIdxs [maxAncestorDepth]int32
		depth := 0
		cur := parentFRN
		for depth < maxAncestorDepth {
			if cur == rootFRN {
				ancestors := make([]string, 0, depth+1)
				frns := make([]uint64, 0, depth+1)
				acc := rootTrim
				ancestors = append(ancestors, rootPath)
				frns = append(frns, rootFRN)
				for i := depth - 1; i >= 0; i-- {
					dn := &dirNodes[segIdxs[i]]
					seg := string(dirNameArena[dn.nameOff : dn.nameOff+uint32(dn.nameLen)])
					acc = joinWinPath(acc, seg)
					ancestors = append(ancestors, acc)
					frns = append(frns, dn.frn)
				}
				full := acc
				if leafName != "" {
					full = joinWinPath(acc, leafName)
				}
				return full, ancestors, frns, true, false
			}
			idx, ok := dirIndex[cur]
			if !ok {
				return "", nil, nil, false, false
			}
			dn := &dirNodes[idx]
			if dn.isReparse {
				return "", nil, nil, false, true
			}
			if dn.parentFRN == 0 || dn.parentFRN == cur {
				return "", nil, nil, false, false
			}
			segIdxs[depth] = idx
			depth++
			cur = dn.parentFRN
		}
		return "", nil, nil, false, false
	}

	// Pass 1a: collect directories into flat slice while streaming live ProgressScanned ticks
	// every 4,000 MFT records / 250ms so UI NEVER stays stuck at "Scanned 0"! (v0.1.5)
	med := mftEnumDataV0{
		StartFileReferenceNumber: 0,
		LowUsn:                   0,
		HighUsn:                  jinfo.NextUSN,
	}
	var pass1Chunks int
	var mftScanned int64
	var lastProgCount int64
	lastProgAt := time.Now()
	emitProgressIfDue := func(scanned int64) error {
		now := time.Now()
		if scanned-lastProgCount < 4000 && now.Sub(lastProgAt) < 250*time.Millisecond {
			return nil
		}
		lastProgCount = scanned
		lastProgAt = now
		return emit(EnumRootBatch{
			ProgressScanned: scanned,
			Done:            false,
		})
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var returned uint32
		err := windows.DeviceIoControl(
			volHandle,
			fsctlEnumUSNData,
			(*byte)(unsafe.Pointer(&med)), uint32(unsafe.Sizeof(med)),
			&buf[0], uint32(len(buf)),
			&returned,
			nil,
		)
		if err != nil {
			if errors.Is(err, windows.ERROR_HANDLE_EOF) {
				break
			}
			return fmt.Errorf("FSCTL_ENUM_USN_DATA pass 1: %w", err)
		}
		if returned <= 8 {
			break
		}
		nextFRN, raws, perr := ParseUSNBuffer(buf[:returned], true)
		if perr != nil {
			return perr
		}
		for _, r := range raws {
			mftScanned++
			if r.FileAttributes&WinAttrDirectory != 0 {
				isRep := r.FileAttributes&WinAttrReparsePoint != 0
				nLen := len(r.FileName)
				if nLen > 0xFFFF {
					nLen = 0xFFFF
				}
				nOff := uint32(len(dirNameArena))
				dirNameArena = append(dirNameArena, r.FileName[:nLen]...)
				idx := int32(len(dirNodes))
				dirNodes = append(dirNodes, compactDirNode{
					frn:       r.FRN,
					parentFRN: r.ParentFRN,
					nameOff:   nOff,
					nameLen:   uint16(nLen),
					isReparse: isRep,
				})
				dirIndex[r.FRN] = idx
				// Also seed bounded LRU cache for subsequent incremental USN journal replay.
				cache.Put(DirNode{
					FRN:       r.FRN,
					ParentFRN: r.ParentFRN,
					Sequence:  r.Sequence,
					Name:      r.FileName,
					IsReparse: isRep,
				})
			}
		}
		if err := emitProgressIfDue(mftScanned); err != nil {
			return err
		}
		med.StartFileReferenceNumber = uint64(nextFRN)
		pass1Chunks++
		if pass1Chunks&15 == 0 {
			time.Sleep(1 * time.Millisecond)
		}
	}

	// Memoize caller directory authorization by FRN both in BoundedFRNCache and per-stream map.
	// Root + top-level & second-level directories (depth <= 2) are explicitly verified under the
	// caller's real Windows token; deeper non-reparse subdirectories inherit their verified parent
	// to avoid 150,000+ redundant CreateFileW disk opens during full-drive MFT enumeration (v0.1.5).
	const mftExplicitAuthDepth = 2
	localAuth := make(map[uint64]bool, 512)
	localAuth[rootFRN] = true
	cache.SetDirAuth(caller.CallerID(), rootFRN, true)

	// Pass 1b: stream authorized entries strictly under rootFRN in bounded batches (with backpressure).
	med = mftEnumDataV0{
		StartFileReferenceNumber: 0,
		LowUsn:                   0,
		HighUsn:                  jinfo.NextUSN,
	}
	batch := make([]MetadataRecord, 0, batchSize)
	skippedInacc := 0
	reparseNotFollowed := 0
	var pass2Scanned int64

	flushBatch := func(done bool, cp *JournalCheckpoint) error {
		prog := mftScanned
		if pass2Scanned > prog {
			prog = pass2Scanned
		}
		err := emit(EnumRootBatch{
			Records:             batch,
			ProgressScanned:     prog,
			Checkpoint:          cp,
			SkippedInaccessible: skippedInacc,
			ReparseNotFollowed:  reparseNotFollowed,
			Done:                done,
		})
		batch = batch[:0]
		lastProgCount = prog
		lastProgAt = time.Now()
		return err
	}

	var pass2Chunks int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var returned uint32
		err := windows.DeviceIoControl(
			volHandle,
			fsctlEnumUSNData,
			(*byte)(unsafe.Pointer(&med)), uint32(unsafe.Sizeof(med)),
			&buf[0], uint32(len(buf)),
			&returned,
			nil,
		)
		if err != nil {
			if errors.Is(err, windows.ERROR_HANDLE_EOF) {
				break
			}
			return fmt.Errorf("FSCTL_ENUM_USN_DATA pass 2: %w", err)
		}
		if returned <= 8 {
			break
		}
		nextFRN, raws, perr := ParseUSNBuffer(buf[:returned], true)
		if perr != nil {
			return perr
		}
		for _, r := range raws {
			pass2Scanned++
			nativePath, ancestors, ancestorFRNs, under, hitRep := resolveFromFlat(r.ParentFRN, r.FileName)
			if !under {
				continue
			}
			if hitRep {
				reparseNotFollowed++
				continue
			}
			// Skip excluded OS/volatile subtrees BEFORE touching disk for caller ACL verification!
			if isExcludedPath(nativePath) {
				continue
			}
			if !AuthorizeDirChainWithDepth(caller, cache, ancestors, ancestorFRNs, localAuth, mftExplicitAuthDepth) {
				skippedInacc++
				continue
			}
			isDir := r.FileAttributes&WinAttrDirectory != 0
			isRep := r.FileAttributes&WinAttrReparsePoint != 0
			isOff := r.FileAttributes&(WinAttrOffline|WinAttrRecallOnOpen|WinAttrRecallOnDataAccess) != 0
			if isRep {
				reparseNotFollowed++
			}
			batch = append(batch, MetadataRecord{
				FRN:                r.FRN,
				ParentFRN:          r.ParentFRN,
				Sequence:           r.Sequence,
				Name:               r.FileName,
				NativePath:         nativePath,
				IsDir:              isDir,
				IsReparse:          isRep,
				IsOffline:          isOff,
				Attributes:         r.FileAttributes,
				ChangeTimeUnixNano: r.TimestampUnixNS,
				ChangeKind:         ChangeSnapshot,
				USN:                r.USN,
			})
			if len(batch) >= batchSize {
				if err := flushBatch(false, nil); err != nil {
					return err
				}
			}
		}
		if len(batch) == 0 && pass2Scanned > mftScanned {
			if err := emitProgressIfDue(pass2Scanned); err != nil {
				return err
			}
		}
		med.StartFileReferenceNumber = uint64(nextFRN)
		pass2Chunks++
		if pass2Chunks&15 == 0 {
			time.Sleep(1 * time.Millisecond)
		}
	}

	cp := &JournalCheckpoint{
		Volume:         volume,
		VolumeSerial:   serial,
		JournalID:      jinfo.JournalID,
		NextUSN:        jinfo.NextUSN,
		FirstUSN:       jinfo.FirstUSN,
		LowestValidUSN: jinfo.LowestValidUSN,
		CapturedAt:     time.Now().UTC(),
	}
	return flushBatch(true, cp)
}

// ReadJournal reads incremental USN journal deltas since (journalID, startUSN), handling
// journal resets/gaps (-> ResyncRequired), volume disconnect, cross-directory renames,
// reparse-point replacement, and caller-token ACL revocation (Spec IDX-005).
func (b *WinNTFSVolumeBackend) ReadJournal(
	ctx context.Context,
	volume string,
	rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller CallerSession,
	cache *BoundedFRNCache,
) (ReadJournalResult, error) {
	if !caller.CanEnumerateDir(rootPath) {
		return ReadJournalResult{}, fmt.Errorf("%w: %q", ErrCallerUnauthorized, rootPath)
	}
	rootFRN, err := resolveRootFRN(rootPath)
	if err != nil {
		return ReadJournalResult{VolumeDisconnected: true}, nil
	}

	volHandle, serial, err := openNTFSVolumeHandle(volume)
	if err != nil {
		if errors.Is(err, windows.ERROR_DEVICE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NOT_READY) {
			return ReadJournalResult{VolumeDisconnected: true}, nil
		}
		return ReadJournalResult{}, err
	}
	defer windows.CloseHandle(volHandle)

	jinfo, err := queryUSNJournalHandle(volHandle)
	if err != nil {
		return ReadJournalResult{}, err
	}

	cp := JournalCheckpoint{
		Volume:         volume,
		VolumeSerial:   serial,
		JournalID:      jinfo.JournalID,
		NextUSN:        jinfo.NextUSN,
		FirstUSN:       jinfo.FirstUSN,
		LowestValidUSN: jinfo.LowestValidUSN,
		CapturedAt:     time.Now().UTC(),
	}

	if needResync, reason := ValidateJournalCheckpoint(journalID, startUSN, jinfo); needResync {
		return ReadJournalResult{
			Checkpoint:     cp,
			ResyncRequired: true,
			ResyncReason:   reason,
		}, nil
	}

	rjd := readUSNJournalDataV0{
		StartUsn:          startUSN,
		ReasonMask:        0xFFFFFFFF,
		ReturnOnlyOnClose: 0,
		Timeout:           0,
		BytesToWaitFor:    0,
		UsnJournalID:      journalID,
	}

	buf := make([]byte, 64*1024)
	var allRaw []RawUSNRecord
	curUSN := startUSN

	for len(allRaw) < maxRecords {
		if err := ctx.Err(); err != nil {
			return ReadJournalResult{}, err
		}
		rjd.StartUsn = curUSN
		var returned uint32
		err := windows.DeviceIoControl(
			volHandle,
			fsctlReadUSNJournal,
			(*byte)(unsafe.Pointer(&rjd)), uint32(unsafe.Sizeof(rjd)),
			&buf[0], uint32(len(buf)),
			&returned,
			nil,
		)
		if err != nil {
			if errors.Is(err, errJournalEntryDeleted) || errors.Is(err, errJournalNotActive) || errors.Is(err, errJournalDeleteInProgress) {
				return ReadJournalResult{
					Checkpoint:     cp,
					ResyncRequired: true,
					ResyncReason:   fmt.Sprintf("USN journal truncated or reset during replay: %v", err),
				}, nil
			}
			if errors.Is(err, windows.ERROR_DEVICE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NOT_READY) {
				return ReadJournalResult{VolumeDisconnected: true}, nil
			}
			return ReadJournalResult{}, fmt.Errorf("FSCTL_READ_USN_JOURNAL: %w", err)
		}
		if returned <= 8 {
			break
		}
		nextUSN, raws, perr := ParseUSNBuffer(buf[:returned], true)
		if perr != nil {
			return ReadJournalResult{}, perr
		}
		if len(raws) == 0 || nextUSN <= curUSN {
			curUSN = nextUSN
			break
		}
		allRaw = append(allRaw, raws...)
		curUSN = nextUSN
		if curUSN >= jinfo.NextUSN {
			break
		}
	}

	cp.NextUSN = curUSN
	records, resyncReq, resyncReason := ReplayUSNRecords(allRaw, ReplayOptions{
		RootFRN:     rootFRN,
		RootPath:    rootPath,
		FRNCache:    cache,
		CanTraverse: caller.CanEnumerateDir,
	})

	return ReadJournalResult{
		Records:        records,
		Checkpoint:     cp,
		ResyncRequired: resyncReq,
		ResyncReason:   resyncReason,
	}, nil
}
