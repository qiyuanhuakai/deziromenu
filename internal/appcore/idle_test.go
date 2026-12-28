package appcore

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type plannedIdleClient struct {
	*pausableMock
	t     *testing.T
	acked bool
	err   error
	plans chan context.Context
}

func (e *plannedIdleClient) PauseUntil(ctx context.Context, deadline time.Time, unload bool) (bool, error) {
	if !unload || time.Until(deadline) != 4650*time.Millisecond {
		e.t.Errorf("release policy changed: unload=%v remaining=%v", unload, time.Until(deadline))
	}
	e.plans <- ctx
	return e.acked, e.err
}

func TestIdleReleaseOwnership(t *testing.T) {
	for _, tt := range []struct {
		name                       string
		accepted, disabled, reopen bool
		err                        error
	}{
		{"acknowledged", true, false, false, nil},
		{"cancel after acknowledgement", true, false, true, nil},
		{"old daemon only paused", false, false, false, nil},
		{"old daemon rejected extension", false, false, false, errors.New("unsupported")},
		{"reopen on legacy path", false, false, true, nil},
		{"preserve caches", false, true, false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cli := &plannedIdleClient{
					pausableMock: &pausableMock{mockEngine: newMockEngine()},
					t:            t, acked: tt.accepted, err: tt.err, plans: make(chan context.Context, 2),
				}
				c := &Core{loopCtx: t.Context(), panelHidden: true, engine: cli}
				c.vm.BackendConnected = true
				c.config.PerformanceMode = model.PerformanceAdvanced
				c.vm.LowMemory = model.LowMemoryConfig{IdleSeconds: 5, TrimWorkingSetOnHide: !tt.disabled, TrimEngineMemoryOnHide: !tt.disabled, UnloadWorkersOnHide: true}
				type callback struct {
					ctx  context.Context
					trim bool
				}
				calls := make(chan callback, 2)
				c.opts.OnPanelIdle = func(ctx context.Context, trim bool) { calls <- callback{ctx, trim} }
				defer c.cancelIdleGCLocked()
				c.scheduleIdleGCLocked()
				time.Sleep(400 * time.Millisecond)
				synctest.Wait()
				if cli.idleCalls.Load() != 0 || len(calls) != 0 {
					t.Fatal("premature cleanup")
				}
				if (cli.pauses.Load() == 1) != (tt.disabled || tt.err != nil) {
					t.Fatalf("pauses=%d", cli.pauses.Load())
				}
				var plan context.Context
				if tt.disabled {
					if len(cli.plans) != 0 {
						t.Fatal("armed a disabled release")
					}
				} else {
					if len(cli.plans) != 1 {
						t.Fatal("did not request one release")
					}
					plan = <-cli.plans
					if plan.Err() != nil {
						t.Fatal("cancelled an accepted plan")
					}
				}
				if tt.reopen {
					c.cancelIdleGCLocked()
				}
				time.Sleep(6 * time.Second)
				synctest.Wait()
				if tt.reopen {
					if plan.Err() == nil || len(calls) != 0 || cli.idleCalls.Load() != 0 {
						t.Fatal("cleanup outlived reopen")
					}
					return
				}
				if len(calls) != 1 {
					t.Fatalf("idle callbacks=%d", len(calls))
				}
				r := <-calls
				if r.trim == tt.disabled || r.ctx.Err() != nil {
					t.Fatal("incorrect working-set policy")
				}
				if (cli.idleCalls.Load() == 1) != (!tt.disabled && !tt.accepted) {
					t.Fatalf("fallback calls=%d", cli.idleCalls.Load())
				}
				c.cancelIdleGCLocked()
				if r.ctx.Err() == nil {
					t.Fatal("queued GUI callback survived reopen")
				}
			})
		})
	}
}

type unavailableEngine struct {
	*mockEngine
	attempts atomic.Int32
}

func (e *unavailableEngine) Hello(context.Context) (*protocol.HelloResult, error) {
	e.attempts.Add(1)
	return nil, errors.New("simulated disconnect")
}

func TestReconnectSleepsWhilePanelHidden(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "hide during backoff", true: "login"}[hidden], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				eng := &unavailableEngine{mockEngine: newMockEngine()}
				c, err := New(CoreOptions{Desktop: newMockDesktop(), Engine: eng, StartHidden: hidden, OnPanelIdle: func(context.Context, bool) {}})
				if err != nil {
					t.Fatal(err)
				}
				c.Start(t.Context())
				defer c.Close()
				synctest.Wait()
				if !hidden {
					if err := c.DispatchSync(Action{Type: ActionPanelHidden}); err != nil {
						t.Fatal(err)
					}
				}
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				if got := eng.attempts.Load(); got != 1 {
					t.Fatalf("hidden retries, total calls %d", got)
				}
				for range 2 {
					if err := c.DispatchSync(Action{Type: ActionPanelShown}); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				if got := eng.attempts.Load(); got != 2 {
					t.Fatalf("want one immediate retry on reveal, total calls %d", got)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if got := eng.attempts.Load(); got != 3 {
					t.Fatalf("foreground backoff not restored, total calls %d", got)
				}
			})
		})
	}
}

func TestWindowReleaseWaitsForContinuousIdle(t *testing.T) {
	for _, trim := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := &Core{loopCtx: t.Context(), panelHidden: true}
			c.config.PerformanceMode = model.PerformanceAdvanced
			c.vm.LowMemory = model.LowMemoryConfig{Enabled: true, IdleSeconds: 5, DestroyWindowOnHide: true, TrimWorkingSetOnHide: trim}
			calls := make(chan context.Context, 2)
			c.opts.OnPanelIdle = func(ctx context.Context, requested bool) {
				if requested != trim {
					t.Errorf("trim=%t want %t", requested, trim)
				}
				calls <- ctx
			}
			defer c.cancelIdleGCLocked()
			c.scheduleIdleGCLocked()
			time.Sleep(4 * time.Second)
			synctest.Wait()
			if len(calls) != 0 {
				t.Fatal("short hide disposed of a warm window")
			}
			c.cancelIdleGCLocked()
			c.scheduleIdleGCLocked()
			time.Sleep(4 * time.Second)
			synctest.Wait()
			if len(calls) != 0 {
				t.Fatal("stale timer survived a reopen")
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if len(calls) != 1 {
				t.Fatal("expected one release after five uninterrupted seconds")
			}
			idle := <-calls
			if idle.Err() != nil {
				t.Fatal("idle cleanup already canceled")
			}
			c.cancelIdleGCLocked()
			if idle.Err() == nil {
				t.Fatal("reopening did not invalidate pending UI work")
			}
		})
	}
}

func TestPinnedPanelTrimsWithoutWaitingForTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Core{loopCtx: t.Context(), panelHidden: true}
		c.config.PerformanceMode = model.PerformanceAdvanced
		c.vm.WindowPinned = true
		c.vm.LowMemory = model.LowMemoryConfig{Enabled: true, IdleSeconds: 60, DestroyWindowOnHide: true, TrimWorkingSetOnHide: true}
		trimmed := make(chan bool, 1)
		c.opts.OnPanelIdle = func(_ context.Context, trim bool) { trimmed <- trim }
		c.scheduleIdleGCLocked()
		defer c.cancelIdleGCLocked()
		time.Sleep(time.Second)
		synctest.Wait()
		if len(trimmed) != 1 || !<-trimmed {
			t.Fatal("pinned windows never tear down and should use the normal trim delay")
		}
	})
}
