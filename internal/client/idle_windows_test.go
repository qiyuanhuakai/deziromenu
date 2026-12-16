package client

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type testPipe struct{ net.Conn }

func (testPipe) PeerUID() int       { return 0 }
func (testPipe) PeerVerified() bool { return true }

func TestPauseUntilCancelsOnlyOutstandingRequests(t *testing.T) {
	for _, kind := range []string{"reopen", "deadline", "lost response", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				defer b.Close()
				c := New(Options{AutoStart: func(context.Context) error { panic("restarted for cancellation") }})
				c.conn = testPipe{a}
				c.hello = &protocol.HelloResult{}
				go c.readLoop(c.conn)
				defer c.Close()
				frames := make(chan protocol.Frame, 4)
				go func() {
					r := protocol.NewFrameReader(b)
					for {
						f, err := r.ReadFrame()
						if err != nil {
							return
						}
						frames <- f
						var out any = protocol.CancelResult{Cancelled: true}
						if f.Method == protocol.MethodMemoryTrim {
							if kind == "lost response" {
								continue
							}
							res := protocol.MemoryTrimResult{}
							if kind != "legacy" {
								res.ReleaseID = f.ID
							}
							out = res
						}
						response, err := protocol.NewResponse(f.ID, out)
						if err != nil || protocol.WriteFrame(b, response) != nil {
							return
						}
					}
				}()
				ctx, reopen := context.WithCancel(t.Context())
				defer reopen()
				armed, err := c.PauseUntil(ctx, time.Now().Add(5*time.Second), true)
				if (err != nil) != (kind == "lost response") || armed != (kind == "reopen" || kind == "deadline") {
					t.Fatalf("ack=%v err=%v", armed, err)
				}
				pause := <-frames
				var p protocol.MemoryTrimParams
				if pause.UnmarshalParams(&p) != nil || !p.PanelHidden || p.ClearCaches || p.TrimWorkingSet || !p.ReleaseWorkers || p.ReleaseAfterMS != 5000 {
					t.Fatalf("request %+v", p)
				}
				if kind == "deadline" {
					time.Sleep(6 * time.Second)
				}
				reopen()
				synctest.Wait()
				if kind == "reopen" || kind == "lost response" {
					var cancel protocol.CancelParams
					if len(frames) != 1 {
						t.Fatalf("cancellation count %d", len(frames))
					}
					f := <-frames
					if f.Method != protocol.MethodCancel || f.UnmarshalParams(&cancel) != nil || cancel.RequestID != pause.ID {
						t.Fatalf("wrong cancellation %+v", cancel)
					}
				} else if len(frames) != 0 {
					t.Fatalf("unneeded IPC %d", len(frames))
				}
			})
		})
	}
}

func TestIdleDoesNotRestartLostDaemon(t *testing.T) {
	c := New(Options{AutoStart: func(context.Context) error {
		t.Fatal("started daemon on a hidden panel")
		return nil
	}})
	defer c.Close()
	ctx := t.Context()
	if ok, err := c.PauseUntil(ctx, time.Now().Add(time.Second), true); err == nil || ok {
		t.Fatal("armed a plan without a connection")
	}
	if c.PauseIdle(ctx) == nil || c.ReleaseIdle(ctx, true, false) == nil {
		t.Fatal("reported a successful release without a connection")
	}
	c.cancelConnected("expired")
	if c.Cancel(ctx, protocol.CancelParams{RequestID: "expired"}) == nil {
		t.Fatal("reported cancellation without a connection")
	}
}

func TestCancelledIdleSkipsWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		defer b.Close()
		c := New(Options{})
		c.conn = testPipe{a}
		c.hello = &protocol.HelloResult{}
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if c.PauseIdle(ctx) == nil || len(c.pending) != 0 {
			t.Fatal("cancelled request was retained")
		}
		// No reader was necessary. The pipe should still be usable.
		if c.conn == nil {
			t.Fatal("dropped a live connection")
		}
	})
}
