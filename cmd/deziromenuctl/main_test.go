package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func testAddr(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\DeziroMenu-ctltest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), "run", "deziromenud.sock")
}

func TestCLINoStartReturnsBackendUnavailable(t *testing.T) {
	addr := testAddr(t)
	var out, errBuf bytes.Buffer
	code := run([]string{"--no-start", "--json", "--ipc", addr, "index", "status"}, &out, &errBuf)
	if code != ExitBackendUnavailable {
		t.Fatalf("expected ExitBackendUnavailable (%d), got %d (stderr=%s)", ExitBackendUnavailable, code, errBuf.String())
	}
}

func TestCLIHeadlessSearchSourcesAndDiagnostics(t *testing.T) {
	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		OwnerMode:       model.OwnerModeDaemon,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	addr := testAddr(t)
	srv, err := server.New(server.Options{IPCAddress: addr, Engine: eng})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	dataDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dataDir, "roadmap_v1.md"), []byte("DeziroMenu headless CLI verification"), 0o600)

	// 1. sources add --content
	var out, errBuf bytes.Buffer
	code := run([]string{"--no-start", "--json", "--ipc", addr, "sources", "add", "--content", dataDir}, &out, &errBuf)
	if code != ExitOK {
		t.Fatalf("sources add failed: code=%d stderr=%s", code, errBuf.String())
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)

	// 2. search --scope files --json
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--no-start", "--json", "--ipc", addr, "search", "--scope", "files", "--query", "roadmap"}, &out, &errBuf)
	if code != ExitOK {
		t.Fatalf("search files failed: code=%d stderr=%s", code, errBuf.String())
	}
	var batch model.SearchBatch
	if err := json.Unmarshal(out.Bytes(), &batch); err != nil || len(batch.Items) != 1 {
		t.Fatalf("expected 1 file search hit, err=%v batch=%+v", err, batch)
	}

	// 3. search with no matches returns ExitNoMatches (1)
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--no-start", "--json", "--ipc", addr, "search", "--scope", "files", "--query", "definitely_not_present_xyz"}, &out, &errBuf)
	if code != ExitNoMatches {
		t.Fatalf("expected ExitNoMatches (%d), got %d", ExitNoMatches, code)
	}

	// 4. invalid query syntax returns ExitInvalidArgs (2)
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--no-start", "--json", "--ipc", addr, "search", "--scope", "files", "--query", `unknownfield:abc`}, &out, &errBuf)
	if code != ExitInvalidArgs {
		t.Fatalf("expected ExitInvalidArgs (%d), got %d", ExitInvalidArgs, code)
	}

	// 5. diagnostics --json
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--no-start", "--json", "--ipc", addr, "diagnostics"}, &out, &errBuf)
	if code != ExitOK {
		t.Fatalf("diagnostics failed: code=%d stderr=%s", code, errBuf.String())
	}

	invoke := func(want int, args ...string) {
		t.Helper()
		out.Reset()
		errBuf.Reset()
		code := run(append([]string{"--no-start", "--json", "--ipc", addr}, args...), &out, &errBuf)
		if code != want {
			t.Fatalf("command %v returned %d, want %d: %s", args, code, want, errBuf.String())
		}
		if err := eng.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	id := eng.ListSources().Sources[0].SourceID
	sub := filepath.Join(dataDir, "docs")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	invoke(ExitOK, "content", "configure", "--source", id, "--include", sub, "--exclude", "*.temp", "--encoding", "utf-8")
	invoke(ExitOK, "content", "configure", "--source", id, "--enable=false")
	invoke(ExitOK, "content", "configure", "--source", id, "--disk-budget-mb", "256")
	cp := eng.ListSources().Sources[0].ContentPolicy
	if cp.Enabled || cp.ExplicitEncoding != "utf-8" || !slices.Equal(cp.IncludePaths, []string{sub}) || !slices.Equal(cp.ExcludeGlobs, []string{"*.temp"}) {
		t.Fatalf("CLI replaced existing policy: %+v", cp)
	}
	invoke(ExitInvalidArgs, "content", "configure", "--include", sub)
	invoke(ExitOK, "content", "configure", "--exclude", "*.json")
	if !slices.Equal(eng.ListSources().GlobalContentExcludeGlobs, []string{"*.json"}) {
		t.Fatal("missing exclusion")
	}
	invoke(ExitOK, "content", "configure", "--clear-excludes")
	if len(eng.ListSources().GlobalContentExcludeGlobs) != 0 {
		t.Fatal("empty exclusion list lost over IPC")
	}
	invoke(ExitOK, "sources", "update", "--source", id, "--names=false", "--content=true")
	src := eng.ListSources().Sources[0]
	if !src.ContentPolicy.Enabled || src.NamePolicy.Enabled || !slices.Equal(src.ContentPolicy.IncludePaths, []string{sub}) {
		t.Fatal("failed to switch to content-only mode")
	}
	// 6. daemon stop
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--no-start", "--json", "--ipc", addr, "daemon", "stop"}, &out, &errBuf)
	if code != ExitOK {
		t.Fatalf("daemon stop failed: code=%d stderr=%s", code, errBuf.String())
	}
}
