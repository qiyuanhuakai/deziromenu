package ntfshelper

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type mockCaller struct {
	id          string
	allowedDirs map[string]bool
	mu          sync.RWMutex
}

func (m *mockCaller) CallerID() string { return m.id }
func (m *mockCaller) CanEnumerateDir(dir string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.allowedDirs == nil {
		return true
	}
	return m.allowedDirs[strings.ToLower(dir)]
}
func (m *mockCaller) Close() error { return nil }

type mockVolumeBackend struct {
	elevated    bool
	enumBatches []EnumRootBatch
	journalRes  ReadJournalResult
	enumDelay   time.Duration
}

func (m *mockVolumeBackend) IsElevated() bool { return m.elevated }
func (m *mockVolumeBackend) EnumRoot(
	ctx context.Context,
	volume, rootPath string,
	excludePaths []string,
	batchSize int,
	caller CallerSession,
	cache *BoundedFRNCache,
	emit func(EnumRootBatch) error,
) error {
	if !caller.CanEnumerateDir(rootPath) {
		return ErrCallerUnauthorized
	}
	for _, b := range m.enumBatches {
		if m.enumDelay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(m.enumDelay):
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(b); err != nil {
			return err
		}
	}
	return nil
}

func (m *mockVolumeBackend) ReadJournal(
	ctx context.Context,
	volume, rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller CallerSession,
	cache *BoundedFRNCache,
) (ReadJournalResult, error) {
	if !caller.CanEnumerateDir(rootPath) {
		return ReadJournalResult{}, ErrCallerUnauthorized
	}
	return m.journalRes, nil
}

// memListener implements an in-process net.Listener using net.Pipe so AC-SEC-03 tests run identically on Windows AND Linux!
type memListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newMemListener() *memListener {
	return &memListener{ch: make(chan net.Conn, 8), closed: make(chan struct{})}
}
func (l *memListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case c := <-l.ch:
		return c, nil
	}
}
func (l *memListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}
func (l *memListener) Addr() net.Addr { return &net.UnixAddr{Name: "mem", Net: "mem"} }
func (l *memListener) Dial(ctx context.Context) (net.Conn, error) {
	c1, c2 := net.Pipe()
	select {
	case <-l.closed:
		_ = c1.Close()
		_ = c2.Close()
		return nil, net.ErrClosed
	case l.ch <- c2:
		return c1, nil
	}
}

func TestAC_SEC_03_RejectsForbiddenMethodsOutOfScopeAndUnauthorizedRoots(t *testing.T) {
	ln := newMemListener()
	caller := &mockCaller{
		id: "S-1-5-21-user-a",
		allowedDirs: map[string]bool{
			`c:\users\alice\work`: true,
		},
	}
	backend := &mockVolumeBackend{
		elevated: true,
		enumBatches: []EnumRootBatch{
			{
				Records: []MetadataRecord{{FRN: 100, ParentFRN: 10, Name: "ok.txt", NativePath: `C:\Users\Alice\Work\ok.txt`}},
				Checkpoint: &JournalCheckpoint{
					Volume:    "C:",
					JournalID: 999,
					NextUSN:   5000,
				},
				Done: true,
			},
		},
	}

	srv, err := NewHelperServer(ServerOptions{
		Listener: ln,
		Backend:  backend,
		FallbackAuthorizer: func(net.Conn) (CallerSession, error) {
			return caller, nil
		},
	})
	if err != nil {
		t.Fatalf("NewHelperServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	cli := NewHelperClientWithDialer(ln.Dial)

	// 1. Forbidden arbitrary commands, content reads, app launches, full-volume dumps MUST be rejected (AC-SEC-03).
	forbiddenMethods := []string{
		"exec", "run_command", "shell", "read_file", "read_content",
		"extract_snippet", "launch_app", "enum_all_volumes", "dump_mft",
	}
	for _, m := range forbiddenMethods {
		frame, err := cli.CallRaw(ctx, m, map[string]string{"path": `C:\Windows\System32\cmd.exe`})
		if err != nil {
			t.Fatalf("CallRaw(%q) transport err: %v", m, err)
		}
		if frame.Error == nil || frame.Error.Code != model.ErrActionUnsupported {
			t.Fatalf("AC-SEC-03 VIOLATION: forbidden method %q was not rejected with ACTION_UNSUPPORTED: %+v", m, frame)
		}
	}

	// 2. Out-of-scope / UNC / raw device / traversal roots MUST be rejected before touching volume (AC-SEC-03).
	badRoots := []string{
		"",
		`relative\dir`,
		`\\server\share\docs`,
		`\\.\C:`,
		`\\?\C:\Users\Alice`,
		`C:\Users\Alice\..\Bob`,
		`C:relative`,
	}
	for _, r := range badRoots {
		err := cli.EnumRoot(ctx, EnumRootParams{RootPath: r}, nil)
		if err == nil {
			t.Fatalf("AC-SEC-03 VIOLATION: bad root %q should have been rejected", r)
		}
	}

	// 3. Another user's private directory (unauthorized under caller token) MUST be rejected (AC-SEC-03).
	err = cli.EnumRoot(ctx, EnumRootParams{RootPath: `C:\Users\Bob\Private`}, nil)
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != model.ErrPermissionDenied {
		t.Fatalf("AC-SEC-03 VIOLATION: unauthorized user root should return PERMISSION_DENIED, got %v", err)
	}

	// 4. Authorized root succeeds and returns metadata + checkpoint.
	var got []MetadataRecord
	var gotCP *JournalCheckpoint
	err = cli.EnumRoot(ctx, EnumRootParams{RootPath: `C:\Users\Alice\Work`}, func(b EnumRootBatch) error {
		got = append(got, b.Records...)
		if b.Checkpoint != nil {
			gotCP = b.Checkpoint
		}
		return nil
	})
	if err != nil || len(got) != 1 || gotCP == nil || gotCP.JournalID != 999 {
		t.Fatalf("authorized EnumRoot failed: err=%v records=%d cp=%+v", err, len(got), gotCP)
	}
}

func TestBoundedFRNCacheAndUSNReplayEdgeCases(t *testing.T) {
	// 1. Bounded cache strictly evicts LRU beyond capacity (NEVER stores unbounded database, IDX-005).
	cache := NewBoundedFRNCache(3)
	for i := uint64(1); i <= 10; i++ {
		cache.Put(DirNode{FRN: i, ParentFRN: 100, Name: fmt.Sprintf("d%d", i)})
	}
	if cache.Len() != 3 {
		t.Fatalf("expected FRN cache bounded to 3, got %d", cache.Len())
	}

	// 2. USN_RECORD_V2 binary encode/decode round-trip.
	rec := RawUSNRecord{
		FRN:             0x12345,
		Sequence:        7,
		ParentFRN:       0x100,
		ParentSequence:  2,
		USN:             8888,
		TimestampUnixNS: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC).UnixNano(),
		Reason:          USNReasonFileCreate | USNReasonClose,
		FileAttributes:  0x20,
		FileName:        "报告_2026.pdf",
	}
	var wire []byte
	wire = binary.LittleEndian.AppendUint64(wire, 9000)
	wire = append(wire, EncodeUSNRecordV2(rec)...)
	nextUSN, decoded, err := ParseUSNBuffer(wire, true)
	if err != nil || nextUSN != 9000 || len(decoded) != 1 {
		t.Fatalf("ParseUSNBuffer failed: next=%d len=%d err=%v", nextUSN, len(decoded), err)
	}
	if decoded[0].FRN != rec.FRN || decoded[0].Sequence != 7 || decoded[0].FileName != "报告_2026.pdf" {
		t.Fatalf("decoded USN mismatch: %+v", decoded[0])
	}

	// 3. Journal checkpoint gap & reset detection.
	live := JournalInfo{JournalID: 42, FirstUSN: 1000, LowestValidUSN: 1500, NextUSN: 5000}
	if resync, _ := ValidateJournalCheckpoint(99, 2000, live); !resync {
		t.Fatalf("expected resync on JournalID reset")
	}
	if resync, _ := ValidateJournalCheckpoint(42, 1200, live); !resync {
		t.Fatalf("expected resync on USN truncation gap (1200 < 1500)")
	}
	if resync, _ := ValidateJournalCheckpoint(42, 3000, live); resync {
		t.Fatalf("valid checkpoint 3000 should not require resync")
	}

	// 4. Cross-directory rename, move-out, ACL revocation, and reparse swap replay!
	replayCache := NewBoundedFRNCache(64)
	const rootFRN uint64 = 10
	const dirA uint64 = 20
	const dirB uint64 = 30
	const outsideDir uint64 = 99
	const secretDir uint64 = 40
	replayCache.Put(DirNode{FRN: dirA, ParentFRN: rootFRN, Name: "A"})
	replayCache.Put(DirNode{FRN: dirB, ParentFRN: rootFRN, Name: "B"})
	replayCache.Put(DirNode{FRN: secretDir, ParentFRN: rootFRN, Name: "Secret"})
	replayCache.Put(DirNode{FRN: outsideDir, ParentFRN: 1, Name: "Outside"})

	aclRevoked := false
	raws := []RawUSNRecord{
		// Cross-dir rename inside root: A\doc.txt -> B\doc_moved.txt
		{FRN: 500, ParentFRN: dirA, USN: 101, Reason: USNReasonRenameOldName, FileName: "doc.txt"},
		{FRN: 500, ParentFRN: dirB, USN: 102, Reason: USNReasonRenameNewName, FileName: "doc_moved.txt"},
		// Move OUT of root: A\bye.txt -> Outside\bye.txt (MUST emit deletion, NOT leak outside path!)
		{FRN: 501, ParentFRN: dirA, USN: 103, Reason: USNReasonRenameOldName, FileName: "bye.txt"},
		{FRN: 501, ParentFRN: outsideDir, USN: 104, Reason: USNReasonRenameNewName, FileName: "bye.txt"},
		// Out-of-scope file creation in Outside\other.txt (MUST NEVER be emitted!)
		{FRN: 502, ParentFRN: outsideDir, USN: 105, Reason: USNReasonFileCreate, FileName: "other.txt"},
		// Reparse point swap on dirB (MUST flag resyncRequired & mark reparse!)
		{FRN: dirB, ParentFRN: rootFRN, USN: 106, Reason: USNReasonReparsePointChange, FileAttributes: WinAttrDirectory | WinAttrReparsePoint, FileName: "B"},
		// Security change on Secret dir where caller lost access!
		{FRN: secretDir, ParentFRN: rootFRN, USN: 107, Reason: USNReasonSecurityChange, FileAttributes: WinAttrDirectory, FileName: "Secret"},
	}

	aclRevoked = true
	events, resyncReq, _ := ReplayUSNRecords(raws, ReplayOptions{
		RootFRN:  rootFRN,
		RootPath: `C:\Work`,
		FRNCache: replayCache,
		CanTraverse: func(dir string) bool {
			if aclRevoked && strings.EqualFold(dir, `C:\Work\Secret`) {
				return false
			}
			return true
		},
	})
	if !resyncReq {
		t.Fatalf("expected resyncRequired=true after reparse swap / ACL revoke")
	}
	foundRename, foundMoveOutDel, foundACLRevoke := false, false, false
	for _, ev := range events {
		if strings.Contains(ev.NativePath, "Outside") {
			t.Fatalf("AC-SEC-03 VIOLATION: out-of-scope path leaked: %+v", ev)
		}
		if ev.ChangeKind == ChangeRenamed && ev.OldNativePath == `C:\Work\A\doc.txt` && ev.NativePath == `C:\Work\B\doc_moved.txt` {
			foundRename = true
		}
		if ev.ChangeKind == ChangeDeleted && ev.NativePath == `C:\Work\A\bye.txt` {
			foundMoveOutDel = true
		}
		if ev.ChangeKind == ChangeACLRevoked && ev.NativePath == `C:\Work\Secret` {
			foundACLRevoke = true
		}
	}
	if !foundRename || !foundMoveOutDel || !foundACLRevoke {
		t.Fatalf("missing expected replay events: rename=%v moveOut=%v aclRevoke=%v events=%+v", foundRename, foundMoveOutDel, foundACLRevoke, events)
	}
}

func TestWindowsRealNamedPipeTokenAuthAndLiveProbe(t *testing.T) {
	if runtime.GOOS != "windows" {
		// On Linux verify Probe cleanly reports unavailable/Windows-only without crashing.
		cli := NewHelperClient("")
		st := cli.Probe(context.Background())
		if st.Available {
			t.Fatalf("NTFS helper must not report available on Linux")
		}
		return
	}

	pipe := fmt.Sprintf(`\\.\pipe\DeziroMenu-ntfs-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	srv, err := NewHelperServer(ServerOptions{PipeName: pipe})
	if err != nil {
		t.Fatalf("NewHelperServer(real pipe): %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	cli := NewHelperClient(pipe)
	st := cli.Probe(ctx)
	if !st.Running || st.ProtocolVersion != HelperProtocolVersion {
		t.Fatalf("expected live helper pipe status Running=true, got %+v", st)
	}

	// Prove forbidden method is rejected over real Windows Named Pipe with ImpersonateNamedPipeClient!
	frame, err := cli.CallRaw(ctx, "exec", map[string]string{"cmd": "whoami"})
	if err != nil {
		t.Fatalf("CallRaw over real pipe: %v", err)
	}
	if frame.Error == nil || frame.Error.Code != model.ErrActionUnsupported {
		t.Fatalf("expected ACTION_UNSUPPORTED over real pipe, got %+v", frame)
	}

	// Probe real temp directory on Windows NTFS volume:
	// - If running elevated: EnumRoot MUST succeed and return real files + journal checkpoint!
	// - If running as ordinary user: EnumRoot MUST fail cleanly with ErrPermissionDenied (elevation required),
	//   proving graceful fallback without crashing!
	tmpDir := t.TempDir()
	_ = os.WriteFile(tmpDir+`\probe.txt`, []byte("ntfs"), 0o600)
	var count int
	err = cli.EnumRoot(ctx, EnumRootParams{RootPath: tmpDir}, func(b EnumRootBatch) error {
		count += len(b.Records)
		return nil
	})
	if IsCurrentProcessElevated() {
		if err != nil || count == 0 {
			t.Fatalf("elevated real NTFS EnumRoot failed: count=%d err=%v", count, err)
		}
		t.Logf("ELEVATED real NTFS EnumRoot succeeded: %d records under %s", count, tmpDir)
	} else {
		if err == nil {
			t.Fatalf("unexpected non-elevated raw NTFS volume access success")
		}
		t.Logf("Standard-user real NTFS probe cleanly reported elevation required: %v", err)
	}
}
