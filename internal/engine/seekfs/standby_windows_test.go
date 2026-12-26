package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"golang.org/x/sys/windows"
)

type standbyProbe struct {
	endpoint
	calls atomic.Int32
	trims atomic.Int32
}

func standbyPipe(t *testing.T, reply func(int32) response) *standbyProbe {
	t.Helper()
	name := `\\.\pipe\dz-standby-` + uuid.NewString()
	ln, err := platform.ListenIPC(name)
	if err != nil {
		t.Fatal(err)
	}
	probe := &standbyProbe{endpoint: endpoint{pipe: name, pid: os.Getpid()}}
	done := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-done })
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(time.Second))
			var q request
			if json.NewDecoder(c).Decode(&q) == nil {
				if q.Command != "info" || !q.MenuStandby || q.MenuResume {
					t.Errorf("unexpected standby request %+v", q)
				}
				if q.MenuIdle {
					probe.trims.Add(1)
				}
				res := reply(probe.calls.Add(1))
				res.OK = true
				if json.NewEncoder(c).Encode(res) == nil {
					// Keep the pipe open until the caller reads the response.
					var ack [1]byte
					_, _ = c.Read(ack[:])
				}
			}
			c.Close()
		}
	}()
	return probe
}

func newStandbyEngine(t *testing.T, remote, walk endpoint) (*Engine, *time.Timer) {
	t.Helper()
	timer := time.NewTimer(time.Hour)
	t.Cleanup(func() { timer.Stop() })
	if remote.pid != 0 {
		remote.controller = os.Getpid()
	}
	return &Engine{ctx: t.Context(), wake: make(chan struct{}, 1), remote: remote, walkEndpoint: walk, parked: true, idleRequested: true, trimIdle: true}, timer
}

func TestStandbyRetriesOnlyUnconfirmedWorker(t *testing.T) {
	for _, lateRemote := range []bool{true, false} {
		t.Run(fmt.Sprintf("lateRemote=%v", lateRemote), func(t *testing.T) {
			ready := standbyPipe(t, func(int32) response { return response{MenuStandby: true} })
			late := standbyPipe(t, func(n int32) response { return response{MenuStandby: n >= 7} })
			remote, walk := ready, late
			if lateRemote {
				remote, walk = walk, remote
			}
			e, timer := newStandbyEngine(t, remote.endpoint, walk.endpoint)
			control := func(context.Context, int, sessionRequest) (sessionReply, error) {
				t.Fatal("responsive worker should not require a controller call")
				return sessionReply{}, nil
			}
			for _, delay := range []time.Duration{30, 60, 120, 240, 300, 300} {
				e.pauseWorkers(timer, control)
				if _, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true}); err != nil {
					t.Fatal(err)
				}
				if !e.idleRequested || e.standby == nil || e.standby.retry != delay*time.Second {
					t.Fatalf("expected a %ds retry, got %+v", delay, e.standby)
				}
			}
			e.pauseWorkers(timer, control)
			e.pauseWorkers(timer, control) // A queued wake after completion is harmless.
			if e.idleRequested || e.standby != nil || ready.calls.Load() != 1 || ready.trims.Load() != 1 || late.calls.Load() != 7 {
				t.Fatalf("after retries: ready calls=%d trims=%d, late=%d", ready.calls.Load(), ready.trims.Load(), late.calls.Load())
			}
			hide := func(clear bool) {
				t.Helper()
				if _, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: clear, ReleaseWorkers: !clear}); err != nil {
					t.Fatal(err)
				}
				e.pauseWorkers(timer, control)
			}
			hide(true)
			hide(false)
			if ready.calls.Load() != 3 || late.calls.Load() != 9 || ready.trims.Load() != 2 || late.trims.Load() != 8 || e.idleRequested {
				t.Fatalf("later hide / disabled cleanup: ready=%d/%d late=%d/%d", ready.calls.Load(), ready.trims.Load(), late.calls.Load(), late.trims.Load())
			}
		})
	}
}

// Run against the private seekfs image already started by the integration
// test. Its cache release is asynchronous and has a one-second delay.
func checkStandbyWhilePeerRetries(t *testing.T, p *serviceProcess) {
	t.Helper()
	peer := standbyPipe(t, func(n int32) response { return response{MenuStandby: n >= 2} })
	e, timer := newStandbyEngine(t, peer.endpoint, p.endpoint)
	control := func(context.Context, int, sessionRequest) (sessionReply, error) {
		t.Fatal("unexpected control request")
		return sessionReply{}, nil
	}
	before, err := p.info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e.pauseWorkers(timer, control)
	eventually(t, "first release completed", func() bool {
		r, err := p.info(t.Context())
		return err == nil && r.MenuStandby && r.MenuTrimCount > before.MenuTrimCount
	})
	e.pauseWorkers(timer, control)
	if e.idleRequested || peer.calls.Load() != 2 {
		t.Fatal("second worker never acknowledged standby")
	}
	time.Sleep(1300 * time.Millisecond)
	after, err := p.info(t.Context())
	if err != nil || after.PID != p.pid || !after.MenuStandby || after.MenuTrimCount != before.MenuTrimCount+1 {
		t.Fatalf("idle worker changed on peer retry: pid %d trims %d -> %d, %v", after.PID, before.MenuTrimCount, after.MenuTrimCount, err)
	}
}

func TestStandbyRefreshesOnlyOwnedWorker(t *testing.T) {
	next := standbyPipe(t, func(int32) response { return response{MenuStandby: true} })
	controller := os.Getpid()
	stale := endpoint{pipe: next.pipe + "-gone", pid: next.pid + 1, controller: controller}
	for _, tc := range []struct {
		name   string
		reply  sessionReply
		err    error
		done   bool
		target endpoint
	}{
		{"replaced", sessionReply{ControllerPID: controller, PID: next.pid, Pipe: next.pipe}, nil, true, endpoint{controller: controller, pid: next.pid, pipe: next.pipe}},
		{"parked", sessionReply{ControllerPID: controller, Parked: true}, nil, true, endpoint{controller: controller}},
		{"gone", sessionReply{}, fmt.Errorf("no session: %w", windows.ERROR_FILE_NOT_FOUND), true, endpoint{}},
		{"superseded", sessionReply{}, errPipeOwnerChanged, true, endpoint{}},
		{"transient", sessionReply{}, context.DeadlineExceeded, false, stale},
		{"other", sessionReply{ControllerPID: controller + 1, PID: next.pid, Pipe: next.pipe}, nil, false, stale},
		{"invalid", sessionReply{ControllerPID: controller, PID: next.pid, Pipe: "not a pipe"}, nil, false, stale},
		{"same", sessionReply{ControllerPID: controller, PID: stale.pid, Pipe: stale.pipe}, nil, false, stale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, timer := newStandbyEngine(t, stale, endpoint{})
			e.pauseWorkers(timer, func(_ context.Context, pid int, r sessionRequest) (sessionReply, error) {
				if r.Action != "status" || pid != controller {
					t.Fatalf("unexpected %d %+v", pid, r)
				}
				return tc.reply, tc.err
			})
			if e.idleRequested == tc.done || e.remote != tc.target {
				t.Fatalf("pending=%t remote=%+v", e.idleRequested, e.remote)
			}
		})
	}
	if next.calls.Load() != 1 || next.trims.Load() != 1 {
		t.Fatalf("replacement calls=%d trims=%d", next.calls.Load(), next.trims.Load())
	}
}

func TestStandbyCancelsBlockedProbe(t *testing.T) {
	for _, search := range []bool{false, true} {
		t.Run(fmt.Sprintf("search=%v", search), func(t *testing.T) {
			walk := standbyPipe(t, func(int32) response { return response{MenuStandby: true} })
			e, timer := newStandbyEngine(t, endpoint{pid: 1, pipe: walk.pipe + "-gone"}, walk.endpoint)
			entered := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				var probeErr error
				e.pauseWorkers(timer, func(ctx context.Context, _ int, _ sessionRequest) (sessionReply, error) {
					close(entered)
					<-ctx.Done()
					probeErr = ctx.Err()
					return sessionReply{}, probeErr
				})
				done <- probeErr
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("missing status probe")
			}
			if search {
				// No reconciliation goroutine in this unit test. Cancel the search
				// after the bridge has invalidated standby and queued a real resume.
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan model.SearchBatch, 1)
				go func() { result <- e.Search(ctx, model.SearchRequest{Scope: model.ScopeFiles, RawQuery: "resume"}) }()
				select {
				case <-e.wake:
				case <-time.After(time.Second):
					t.Fatal("search failed to wake engine")
				}
				cancel()
				if b := <-result; b.Completion != model.CompletionCancelled {
					t.Fatal(b.Completion)
				}
			} else if _, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("standby held up the foreground")
			}
			if walk.calls.Load() != 0 || e.standby != nil || e.parked == search || e.idleRequested == search || !search && e.trimIdle {
				t.Fatal("old attempt overrode updated state")
			}
		})
	}
}

func TestStandbyUnloadRequiresCurrentWorker(t *testing.T) {
	worker := standbyPipe(t, func(n int32) response {
		return response{MenuStandby: true, MenuBusy: n == 1, MenuWriting: n == 2, Loading: n == 3}
	})
	e, timer := newStandbyEngine(t, worker.endpoint, endpoint{})
	e.unloadIdle = true
	parks := 0
	control := func(_ context.Context, pid int, r sessionRequest) (sessionReply, error) {
		if r.Action != "park" || r.WorkerPID != worker.pid || pid != os.Getpid() {
			t.Fatalf("unexpected park %+v", r)
		}
		parks++
		return sessionReply{ControllerPID: pid, Parked: true}, nil
	}
	for range 3 {
		e.pauseWorkers(timer, control)
		if !e.idleRequested || parks != 0 {
			t.Fatal("parked busy worker")
		}
	}
	e.pauseWorkers(timer, control)
	if parks != 1 || e.idleRequested || e.remote.pid != 0 || e.remote.controller != os.Getpid() || worker.trims.Load() != 0 {
		t.Fatal("did not park the acknowledged worker")
	}
	// A controller may have replaced the process while the bridge waited.
	// Exercise the real buffered pipe. With a four-digit PID the JSON object
	// fits in the decoder's first 64 bytes, leaving the encoder's newline
	// blocked on an unbuffered net.Pipe while the controller writes its reply.
	session := &volumeSession{p: &serviceProcess{endpoint: worker.endpoint}}
	name := `\\.\pipe\dz-park-` + uuid.NewString()
	ln, err := platform.ListenIPC(name)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for _, stale := range []int{123, 1234, 12345} {
		if stale == worker.pid {
			stale++
		}
		done := make(chan bool, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				done <- true
				return
			}
			done <- serveControl(conn, session)
		}()
		var reply sessionReply
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		err := exchange(ctx, name, os.Getpid(), sessionRequest{Action: "park", WorkerPID: stale}, &reply)
		cancel()
		if err != nil {
			t.Fatalf("park stale PID %d: %v", stale, err)
		}
		if <-done || reply.Error == "" || reply.Parked || reply.PID != worker.pid || session.p == nil || session.p.pid != worker.pid {
			t.Fatalf("parked a replacement worker for stale PID %d: %+v", stale, reply)
		}
	}
}

func TestBackgroundSearchRestoresOnlyBorrowedStandby(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, timer := newStandbyEngine(t, endpoint{}, endpoint{})
		e.idleRequested = false
		e.contentSleeping = true
		// This endpoint must not be contacted by a filename-only search.
		e.walkEndpoint = endpoint{pid: 10, pipe: "sleeping"}
		query := func(background bool) {
			t.Helper()
			e.mu.Lock()
			e.beginSearchLocked(background, false)
			e.parked = false
			e.mu.Unlock()
			e.finishSearch()
		}
		advance := func(d time.Duration) {
			time.Sleep(d)
			synctest.Wait()
		}
		pending := func() bool {
			e.mu.RLock()
			defer e.mu.RUnlock()
			return e.idleRequested
		}
		query(true)
		advance(10 * time.Second)
		query(true)
		advance(6 * time.Second)
		if pending() {
			t.Fatal("old timer interrupted later query")
		}
		advance(10 * time.Second)
		if !pending() || len(e.wake) != 1 || !e.trimIdle {
			t.Fatal("background access lost the earlier idle policy")
		}
		<-e.wake
		e.parked = true
		e.pauseWorkers(timer, nil)
		if e.standby != nil || pending() || e.temporary != nil {
			t.Fatal("untouched document worker was asked to trim again")
		}
		query(true)
		query(false)
		advance(time.Minute)
		if pending() || len(e.wake) != 0 || e.temporary != nil {
			t.Fatal("late command cleanup interrupted foreground")
		}
		query(true)
		advance(time.Minute)
		if pending() || len(e.wake) != 0 {
			t.Fatal("query put an already active engine to sleep")
		}
		e.parked = true
		query(true)
		e.mu.Lock()
		e.beginSearchLocked(true, true)
		e.mu.Unlock()
		advance(time.Minute)
		if pending() || e.temporary == nil || e.temporary.sleepingWalk.pid != 0 {
			t.Fatal("lost concurrent content query")
		}
		e.finishSearch()
		advance(time.Minute)
		if !pending() || len(e.wake) != 1 {
			t.Fatal("did not return to standby after overlapping requests")
		}
	})
}
