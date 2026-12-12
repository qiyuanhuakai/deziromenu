package core_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

type testMemListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newTestMemListener() *testMemListener {
	return &testMemListener{ch: make(chan net.Conn, 8), closed: make(chan struct{})}
}
func (l *testMemListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case c := <-l.ch:
		return c, nil
	}
}
func (l *testMemListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}
func (l *testMemListener) Addr() net.Addr { return &net.UnixAddr{Name: "mem", Net: "mem"} }
func (l *testMemListener) Dial(ctx context.Context) (net.Conn, error) {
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

type allowAllCaller struct{}

func (allowAllCaller) CallerID() string          { return "test-user" }
func (allowAllCaller) CanEnumerateDir(string) bool { return true }
func (allowAllCaller) Close() error              { return nil }

type fakeElevatedBackend struct {
	mu          sync.Mutex
	enumRecords []ntfshelper.MetadataRecord
	journalRes  ntfshelper.ReadJournalResult
}

func (f *fakeElevatedBackend) IsElevated() bool { return true }
func (f *fakeElevatedBackend) EnumRoot(
	ctx context.Context,
	volume, rootPath string,
	excludePaths []string,
	batchSize int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
	emit func(ntfshelper.EnumRootBatch) error,
) error {
	f.mu.Lock()
	recs := append([]ntfshelper.MetadataRecord(nil), f.enumRecords...)
	f.mu.Unlock()
	return emit(ntfshelper.EnumRootBatch{
		Records: recs,
		Checkpoint: &ntfshelper.JournalCheckpoint{
			Volume:    volume,
			JournalID: 777,
			NextUSN:   1000,
		},
		Done: true,
	})
}
func (f *fakeElevatedBackend) ReadJournal(
	ctx context.Context,
	volume, rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
) (ntfshelper.ReadJournalResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.journalRes, nil
}

func TestNTFSHelperGracefulFallbackWhenUnavailable(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "fallback_file.txt"), []byte("hello"), 0o600)

	// Point helper client at a non-existent pipe so NTFS acceleration is unavailable.
	badCli := ntfshelper.NewHelperClient(`\\.\pipe\DeziroMenu-nonexistent-helper-999999`)
	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:         filepath.Join(base, "state"),
		IndexDir:         filepath.Join(base, "index"),
		NTFSHelperClient: badCli,
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	caps := eng.Capabilities()
	if caps.NTFSHelper == nil || caps.NTFSAccelerationAvailable {
		t.Fatalf("expected NTFSHelper info with Available=false, got %+v", caps.NTFSHelper)
	}

	// Request NTFS accelerated mode: MUST fall back cleanly to ordinary directory walk and still index files!
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	stRes := eng.IndexStatus(addRes.Source.SourceID)
	if len(stRes.Statuses) != 1 {
		t.Fatalf("expected 1 status, got %d", len(stRes.Statuses))
	}
	st := stRes.Statuses[0]
	if st.RequestedMode != model.SourceModeNTFSAccelerated {
		t.Fatalf("expected RequestedMode=ntfs_accelerated, got %q", st.RequestedMode)
	}
	if st.Mode != model.SourceModeDirectoryWalk {
		t.Fatalf("expected effective fallback Mode=directory_walk, got %q", st.Mode)
	}
	if st.FallbackReason == "" {
		t.Fatalf("expected non-empty FallbackReason when NTFS helper is absent")
	}

	ast, _ := query.Parse("fallback_file")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "fb1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 {
		t.Fatalf("expected fallback walk to index fallback_file.txt, got %d items", len(batch.Items))
	}
}

func TestNTFSHelperAcceleratedEnumAndJournalReplay(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS path semantics test")
	}
	root := t.TempDir()
	f1 := filepath.Join(root, "mft_alpha.txt")
	f2 := filepath.Join(root, "mft_renamed.txt")
	_ = os.WriteFile(f1, []byte("mft"), 0o600)

	ln := newTestMemListener()
	backend := &fakeElevatedBackend{
		enumRecords: []ntfshelper.MetadataRecord{
			{
				FRN:        1001,
				ParentFRN:  10,
				Name:       "mft_alpha.txt",
				NativePath: f1,
				SizeBytes:  3,
				SizeKnown:  true,
				ChangeKind: ntfshelper.ChangeSnapshot,
			},
		},
		journalRes: ntfshelper.ReadJournalResult{
			Records: []ntfshelper.MetadataRecord{
				{
					FRN:           1001,
					ParentFRN:     10,
					Name:          "mft_renamed.txt",
					NativePath:    f2,
					OldNativePath: f1,
					SizeBytes:     3,
					SizeKnown:     true,
					ChangeKind:    ntfshelper.ChangeRenamed,
					USN:           1050,
				},
			},
			Checkpoint: ntfshelper.JournalCheckpoint{
				Volume:    filepath.VolumeName(root),
				JournalID: 777,
				NextUSN:   1050,
			},
		},
	}

	srv, err := ntfshelper.NewHelperServer(ntfshelper.ServerOptions{
		Listener:           ln,
		Backend:            backend,
		FallbackAuthorizer: func(net.Conn) (ntfshelper.CallerSession, error) { return allowAllCaller{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:         filepath.Join(base, "state"),
		IndexDir:         filepath.Join(base, "index"),
		NTFSHelperClient: ntfshelper.NewHelperClientWithDialer(ln.Dial),
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	caps := eng.Capabilities()
	if !caps.NTFSAccelerationAvailable || caps.NTFSHelper == nil || !caps.NTFSHelper.Available {
		t.Fatalf("expected NTFSAccelerationAvailable=true with running elevated helper, got %+v", caps.NTFSHelper)
	}

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}

	st := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]
	if st.Mode != model.SourceModeNTFSAccelerated {
		t.Fatalf("expected active Mode=ntfs_accelerated, got %q (fallback=%q)", st.Mode, st.FallbackReason)
	}

	astAlpha, _ := query.Parse("mft_alpha")
	b1 := eng.Search(ctx, model.SearchRequest{RequestID: "m1", Scope: model.ScopeFiles, Query: astAlpha, Limit: 10})
	if len(b1.Items) != 1 {
		t.Fatalf("expected 1 hit from NTFS helper enum, got %d", len(b1.Items))
	}

	// Replay USN journal rename event: mft_alpha.txt -> mft_renamed.txt!
	if err := eng.PollNTFSJournal(ctx, addRes.Source.SourceID); err != nil {
		t.Fatalf("PollNTFSJournal: %v", err)
	}
	astRenamed, _ := query.Parse("mft_renamed")
	b2 := eng.Search(ctx, model.SearchRequest{RequestID: "m2", Scope: model.ScopeFiles, Query: astRenamed, Limit: 10})
	if len(b2.Items) != 1 {
		t.Fatalf("expected USN journal rename hit mft_renamed.txt, got %d", len(b2.Items))
	}
	bOld := eng.Search(ctx, model.SearchRequest{RequestID: "m3", Scope: model.ScopeFiles, Query: astAlpha, Limit: 10})
	if len(bOld.Items) != 0 {
		t.Fatalf("expected old name mft_alpha.txt removed after USN rename, got %d", len(bOld.Items))
	}
}
