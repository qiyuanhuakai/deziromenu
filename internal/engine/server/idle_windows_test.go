package server

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type idleProbe struct {
	Engine
	requests chan protocol.MemoryTrimParams
}

func (p *idleProbe) TrimMemoryWithParams(_ context.Context, r protocol.MemoryTrimParams) (*protocol.MemoryTrimResult, error) {
	p.requests <- r
	return &protocol.MemoryTrimResult{}, nil
}
func (*idleProbe) Search(context.Context, model.SearchRequest) model.SearchBatch {
	return model.SearchBatch{}
}

func TestDeferredTrimOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probe := &idleProbe{requests: make(chan protocol.MemoryTrimParams, 16)}
		s := &Server{engine: probe, searchSem: make(chan struct{}, 1)}
		makeConn := func() *clientConn {
			a, b := net.Pipe()
			_ = b.Close()
			return newClientConn(s, a)
		}
		a, b := makeConn(), makeConn()
		defer a.close()
		defer b.close()
		trim := func(c *clientConn, id string, r protocol.MemoryTrimParams) protocol.Frame {
			t.Helper()
			f, err := protocol.NewRequest(id, protocol.MethodMemoryTrim, r)
			if err != nil {
				t.Fatal(err)
			}
			c.dispatch(f)
			return <-c.writeCh
		}
		plan := func(c *clientConn, id string, unload bool) {
			t.Helper()
			resp := trim(c, id, protocol.MemoryTrimParams{PanelHidden: true, ReleaseAfterMS: 5000, ReleaseWorkers: unload})
			var out protocol.MemoryTrimResult
			if resp.Error != nil || resp.UnmarshalResult(&out) != nil || out.ReleaseID != id || out.WorkingSetTrimmed {
				t.Fatalf("bad acknowledgement: %+v", out)
			}
			if got := <-probe.requests; got != (protocol.MemoryTrimParams{PanelHidden: true}) {
				t.Fatalf("early release: %+v", got)
			}
		}
		for _, bad := range []protocol.MemoryTrimParams{
			{ReleaseAfterMS: 5000}, {PanelHidden: true, ReleaseAfterMS: -1},
			{PanelHidden: true, ReleaseAfterMS: 86400001}, {PanelHidden: true, ReleaseAfterMS: 20, ClearCaches: true},
			{PanelHidden: true, ReleaseAfterMS: 20, TrimWorkingSet: true},
		} {
			if trim(a, "bad", bad).Error == nil || len(probe.requests) != 0 {
				t.Fatalf("accepted %+v", bad)
			}
		}
		plan(a, "same", true)
		plan(b, "same", false)
		if !a.cancelRequests("same", 0) || a.cancelRequests("same", 0) {
			t.Fatal("cancellation scope")
		}
		time.Sleep(4999 * time.Millisecond)
		if len(probe.requests) != 0 {
			t.Fatal("released early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(probe.requests) != 1 {
			t.Fatalf("trim count %d", len(probe.requests))
		}
		if got := <-probe.requests; got != (protocol.MemoryTrimParams{PanelHidden: true, TrimWorkingSet: true, ClearCaches: true}) {
			t.Fatalf("cleared wrong plan %+v", got)
		}
		plan(a, "old", false)
		plan(a, "new", true)
		if a.cancelRequests("old", 0) {
			t.Fatal("stale callback cancelled a later hide")
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if len(probe.requests) != 1 || !(<-probe.requests).ReleaseWorkers {
			t.Fatal("did not unload exactly once")
		}
		plan(a, "while searching", true)
		a.handleSearch(model.SearchRequest{RequestID: "query"})
		synctest.Wait()
		<-a.writeCh
		plan(b, "disconnect", true)
		b.close()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if len(probe.requests) != 0 {
			t.Fatal("timer survived foreground search or disconnect")
		}
		plan(a, "prefs", true)
		trim(a, "pause", protocol.MemoryTrimParams{PanelHidden: true})
		<-probe.requests
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if len(probe.requests) != 0 {
			t.Fatal("disabled release still fired")
		}
	})
}
