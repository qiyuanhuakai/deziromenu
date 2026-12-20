package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestMapFileReadOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.idx")
	payload := []byte("deziromenu-mmap-test-payload-0123456789")
	if err := os.WriteFile(p, payload, 0o600); err != nil {
		t.Fatalf("write sample: %v", err)
	}

	mf, err := MapFileReadOnly(p)
	if err != nil {
		t.Fatalf("MapFileReadOnly: %v", err)
	}
	defer mf.Close()

	if mf.Size() != int64(len(payload)) {
		t.Fatalf("expected size %d, got %d", len(payload), mf.Size())
	}
	if !bytes.Equal(mf.Data(), payload) {
		t.Fatalf("mapped content mismatch: got %q", string(mf.Data()))
	}
	if err := mf.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Empty file must fail with ErrEmptyFile.
	emptyPath := filepath.Join(dir, "empty.idx")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	if _, err := MapFileReadOnly(emptyPath); !errors.Is(err, ErrEmptyFile) {
		t.Fatalf("expected ErrEmptyFile, got %v", err)
	}
}

func TestExclusiveFileLockAndInstanceLock(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "engine.lock")

	lock1, err := AcquireFileLock(lockPath, false)
	if err != nil {
		t.Fatalf("AcquireFileLock #1: %v", err)
	}
	if _, err := AcquireFileLock(lockPath, false); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld on second acquire, got %v", err)
	}
	if err := lock1.Release(); err != nil {
		t.Fatalf("Release #1: %v", err)
	}
	lock2, err := AcquireFileLock(lockPath, false)
	if err != nil {
		t.Fatalf("AcquireFileLock after release: %v", err)
	}
	_ = lock2.Release()

	instPath := filepath.Join(dir, "inst.lock")
	info := InstanceLockInfo{
		InstanceID: "inst-test-1",
		PID:        os.Getpid(),
		OwnerMode:  model.OwnerModeDaemon,
		StartedAt:  time.Now().UTC().Truncate(time.Second),
		IPCAddress: "test-addr",
	}
	il1, existing, err := AcquireInstanceLock(instPath, info)
	if err != nil || existing != nil {
		t.Fatalf("AcquireInstanceLock #1 failed: existing=%v err=%v", existing, err)
	}
	defer il1.Release()

	_, existing2, err := AcquireInstanceLock(instPath, info)
	if !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld on second instance lock, got %v", err)
	}
	if existing2 == nil || existing2.InstanceID != "inst-test-1" {
		t.Fatalf("expected existing metadata inst-test-1, got %+v", existing2)
	}
}

func TestCaseSensitiveAndNonUTF8Identity(t *testing.T) {
	// PORT-002: Linux A vs a MUST NOT collide, and backslashes in Linux filenames MUST be preserved.
	idUpper := ComputeOpaqueEntryID("dom1", []byte("/tmp/work/A"), true)
	idLower := ComputeOpaqueEntryID("dom1", []byte("/tmp/work/a"), true)
	if idUpper == idLower {
		t.Fatalf("case-sensitive entry IDs collided: %s == %s", idUpper, idLower)
	}

	idBackslash := ComputeOpaqueEntryID("dom1", []byte(`/tmp/work/foo\bar`), true)
	idSlash := ComputeOpaqueEntryID("dom1", []byte(`/tmp/work/foo/bar`), true)
	if idBackslash == idSlash {
		t.Fatalf("backslash in Linux filename collided with path separator")
	}

	// Non-UTF-8 raw bytes remain distinct and render losslessly flagged.
	rawInvalid1 := []byte{'/', 't', 'm', 'p', '/', 0xff, 'x'}
	rawInvalid2 := []byte{'/', 't', 'm', 'p', '/', 0xfe, 'x'}
	if ComputeOpaqueEntryID("dom1", rawInvalid1, true) == ComputeOpaqueEntryID("dom1", rawInvalid2, true) {
		t.Fatalf("distinct invalid UTF-8 paths collided")
	}
	disp, lossless := DisplaySafeString(rawInvalid1)
	if lossless || disp == "" {
		t.Fatalf("expected lossless=false non-empty display string, got lossless=%v disp=%q", lossless, disp)
	}
}

func TestStatAndProbeFilesystem(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(f, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	id, err := StatFile(f)
	if err != nil {
		t.Fatalf("StatFile: %v", err)
	}
	if id.IsDir || !id.SizeKnown || id.SizeBytes != 5 {
		t.Fatalf("unexpected FileIdentity: %+v", id)
	}
	fsInfo, err := ProbeFilesystem(dir)
	if err != nil {
		t.Fatalf("ProbeFilesystem: %v", err)
	}
	if fsInfo.VolumeID == "" {
		t.Fatalf("expected non-empty VolumeID, got %+v", fsInfo)
	}
	free, total, err := CheckDiskSpace(dir)
	if err != nil || total == 0 || free > total {
		t.Fatalf("CheckDiskSpace unexpected: free=%d total=%d err=%v", free, total, err)
	}
	pstats := ProcessMemoryStats()
	if pstats.WorkingSetBytes == 0 {
		t.Fatalf("expected non-zero WorkingSetBytes from ProcessMemoryStats, got %+v", pstats)
	}
}

func TestWatcherReceivesEventsAndClosesCleanly(t *testing.T) {
	dir := t.TempDir()
	w, err := NewWatcher(WatcherOptions{Root: dir})
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	defer w.Close()

	target := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(target, []byte("abc"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}

	deadline := time.After(3 * time.Second)
	gotEvent := false
	for !gotEvent {
		select {
		case ev, ok := <-w.Events():
			if !ok {
				t.Fatalf("watcher channel closed prematurely")
			}
			if ev.Kind == WatchEventCreate || ev.Kind == WatchEventModify {
				gotEvent = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for watcher event")
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("watcher Close: %v", err)
	}
}

func TestPrivateIPCRoundTrip(t *testing.T) {
	var addr string
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\DeziroMenu-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	} else {
		addr = filepath.Join(t.TempDir(), "run", "test.sock")
	}

	ln, err := ListenIPC(addr)
	if err != nil {
		t.Fatalf("ListenIPC(%q): %v", addr, err)
	}
	defer ln.Close()

	errCh := make(chan error, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			errCh <- aerr
			return
		}
		defer conn.Close()
		buf := make([]byte, 32)
		n, rerr := conn.Read(buf)
		if rerr != nil {
			errCh <- rerr
			return
		}
		_, werr := conn.Write(buf[:n])
		errCh <- werr
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	clientConn, err := DialIPC(ctx, addr)
	if err != nil {
		t.Fatalf("DialIPC: %v", err)
	}
	defer clientConn.Close()
	if !clientConn.PeerVerified() {
		t.Fatalf("expected PeerVerified=true")
	}

	msg := []byte("ping-ipc\n")
	if _, err := clientConn.Write(msg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	reply := make([]byte, len(msg))
	if _, err := io.ReadFull(clientConn, reply); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(reply, msg) {
		t.Fatalf("echo mismatch: got %q", string(reply))
	}
	if err := <-errCh; err != nil {
		t.Fatalf("server goroutine error: %v", err)
	}
}

func TestPrivateIPCRapidAndLargePayloads(t *testing.T) {
	var addr string
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\DeziroMenu-large-%d-%d`, os.Getpid(), time.Now().UnixNano())
	} else {
		addr = filepath.Join(t.TempDir(), "run", "large.sock")
	}

	ln, err := ListenIPC(addr)
	if err != nil {
		t.Fatalf("ListenIPC(%q): %v", addr, err)
	}
	defer ln.Close()

	// Exercise 50 rapid sequential frames including >64 KiB payloads across pipe buffer boundaries.
	const iterations = 50
	const payloadSize = 192 * 1024
	payload := bytes.Repeat([]byte("ABCDEF0123456789"), payloadSize/16)

	errCh := make(chan error, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			errCh <- aerr
			return
		}
		defer conn.Close()
		buf := make([]byte, payloadSize)
		for i := 0; i < iterations; i++ {
			if _, rerr := io.ReadFull(conn, buf); rerr != nil {
				errCh <- fmt.Errorf("server iter %d read: %w", i, rerr)
				return
			}
			if _, werr := conn.Write(buf); werr != nil {
				errCh <- fmt.Errorf("server iter %d write: %w", i, werr)
				return
			}
		}
		errCh <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := DialIPC(ctx, addr)
	if err != nil {
		t.Fatalf("DialIPC: %v", err)
	}
	defer c.Close()

	reply := make([]byte, payloadSize)
	for i := 0; i < iterations; i++ {
		if _, err := c.Write(payload); err != nil {
			t.Fatalf("client iter %d write: %v", i, err)
		}
		if _, err := io.ReadFull(c, reply); err != nil {
			t.Fatalf("client iter %d read: %v", i, err)
		}
		if !bytes.Equal(reply, payload) {
			t.Fatalf("client iter %d payload mismatch", i)
		}
	}
	if err := <-errCh; err != nil {
		t.Fatalf("server error: %v", err)
	}
}

func TestTrimProcessWorkingSet(t *testing.T) {
	if err := TrimProcessWorkingSet(); err != nil {
		t.Fatalf("TrimProcessWorkingSet() returned error: %v", err)
	}
	stats := ProcessMemoryStats()
	if runtime.GOOS == "windows" && stats.WorkingSetBytes == 0 {
		t.Fatalf("expected non-zero WorkingSetBytes after TrimProcessWorkingSet")
	}
}

func TestPathUnderRootMatchesCanonicalComparison(t *testing.T) {
	paths := []string{"/", "/root", "/rooted", "/Root/report", "/root/../other", ".", "a", "A", "a/a", "a/.", "docs\\nested", "docs/nested", "İ", "i/x", "K/sample", "k", "ſ", "s", "文档", "文档/中文", "Ⱥ", "ⱥ/example", "a\xff", "A\xfe/t"}
	for _, cs := range []bool{false, true} {
		for _, p := range paths {
			for _, root := range paths {
				c, r := CanonicalComparePath(p, cs), CanonicalComparePath(root, cs)
				sep := string(filepath.Separator)
				want := c == r || strings.HasPrefix(c, strings.TrimSuffix(r, sep)+sep)
				if PathUnderRoot(p, root, cs) != want {
					t.Fatalf("path=%q root=%q sensitive=%v want=%t", p, root, cs, want)
				}
			}
		}
	}
}
