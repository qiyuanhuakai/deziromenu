package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestBoundedLocalSortPages(t *testing.T) {
	dir := t.TempDir()
	pipe := fmt.Sprintf(`\\.\pipe\deziromenu-pages-%d-%d`, os.Getpid(), time.Now().UnixNano())
	listener, err := platform.ListenIPC(pipe)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer func() { _ = listener.Close(); <-done }()
	// Supply more candidates than can fit in the local sort window. A
	// complete service response is a single page, not the whole result set.
	go func() {
		defer close(done)
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			var req request
			if err := json.NewDecoder(c).Decode(&req); err != nil {
				c.Close()
				return
			}
			offset, _ := strconv.Atoi(req.Cursor)
			var rows []serviceRow
			for i := 0; i < req.Limit; i++ {
				rows = append(rows, serviceRow{Path: filepath.Join(dir, fmt.Sprintf("file%05d", candidateBudget-offset-i))})
			}
			_ = json.NewEncoder(c).Encode(response{OK: true, Rows: rows, NextCursor: strconv.Itoa(offset + len(rows))})
			c.Close()
		}
	}()
	src := model.Source{SourceID: "files", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true}}
	e := &Engine{cfg: configuration{Sources: []model.Source{src}}, routes: []route{{ep: endpoint{pipe: pipe, pid: os.Getpid()}, root: dir, sourceID: "files", elevated: true}}}
	q := model.SearchRequest{Scope: model.ScopeFiles, Limit: 25, Sort: model.SortNameAsc, RawQuery: "file", DeadlineMS: 15000}
	for i := 0; i < 2; i++ {
		b := e.Search(t.Context(), q)
		if b.Error != nil || b.Coverage.CheckedCandidates != candidateBudget || b.Coverage.State != model.CoverageBudgetExhausted || len(b.Items) != 25 || b.NextCursor == "" {
			t.Fatalf("page %d: %d hits, next=%q err=%v coverage=%+v", i, len(b.Items), b.NextCursor, b.Error, b.Coverage)
		}
		if cap(b.Items) > 50 {
			t.Fatal("page pins the entire window")
		}
		for j, it := range b.Items {
			if want := fmt.Sprintf("file%05d", 25*i+j+1); it.DisplayName != want {
				t.Fatalf("got %q want %q", it.DisplayName, want)
			}
		}
		q.Cursor = b.NextCursor
	}
}

func TestDirectoryAccessIsPerRequest(t *testing.T) {
	d := t.TempDir()
	access := directoryAccess{}
	f := filepath.Join(d, "unavailable", "x")
	if access.visible(f) {
		t.Fatal("exposed directory that cannot be listed")
	}
	if err := os.Mkdir(filepath.Dir(f), 0700); err != nil {
		t.Fatal(err)
	}
	if access.visible(f) || !(directoryAccess{}).visible(f) {
		t.Fatal("directory decisions must be scoped to the request")
	}
}

func TestSeekFSHandoffRetainsOwner(t *testing.T) {
	pipe := fmt.Sprintf(`\\.\pipe\deziromenu-handoff-%d-%d`, os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		r, err := (endpoint{pipe: pipe, pid: os.Getpid()}).info(ctx)
		if err == nil && r.PID != os.Getpid() {
			err = errors.New("wrong pid")
		}
		result <- err
	}()
	time.Sleep(12 * time.Millisecond)
	ln, err := platform.ListenIPC(pipe)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctxStop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer ctxStop()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := json.NewDecoder(conn).Decode(&request{}); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(response{OK: true, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	_ = ln.Close()
	expired, stop := context.WithTimeout(t.Context(), time.Millisecond)
	defer stop()
	if _, err := (endpoint{pipe: pipe, pid: os.Getpid()}).info(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost deadline: %v", err)
	}
}
