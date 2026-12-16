package seekfs

import (
	"context"
	"errors"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"golang.org/x/sys/windows"
)

// A CLI or MCP request can temporarily wake an already hidden engine.
// Coalesce adjacent requests for one replay lease. Do not put a previously
// active engine to sleep or create a second timer for interactive searches.
const backgroundSearchGrace = 15 * time.Second

type temporaryWake struct {
	timer        *time.Timer
	sleepingWalk endpoint
}

func (e *Engine) stopTemporaryWakeLocked() {
	if w := e.temporary; w != nil && w.timer != nil {
		w.timer.Stop()
	}
	e.temporary = nil
}

func (e *Engine) beginSearchLocked(background, content bool) {
	prior := e.temporary
	e.stopTemporaryWakeLocked()
	if background && (prior != nil || e.parked || e.idleRequested) {
		// Use a fresh identity. A callback from the previous search might
		// already have fired and be waiting for this lock.
		e.temporary = &temporaryWake{}
		if !content {
			if prior != nil {
				e.temporary.sleepingWalk = prior.sleepingWalk
			} else if e.parked && e.contentSleeping && !e.idleRequested {
				e.temporary.sleepingWalk = e.walkEndpoint
			}
		}
	}
	e.searches++
	e.cancelStandbyLocked()
	e.idleRequested = false
}

func (e *Engine) finishSearch() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.searches--
	w := e.temporary
	if w == nil || e.searches != 0 || e.ctx.Err() != nil {
		return
	}
	w.timer = time.AfterFunc(backgroundSearchGrace, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.temporary == w && e.ctx.Err() == nil {
			e.idleRequested = true
			e.notifyLocked()
		}
	})
}

// Each hide has independent acknowledgements. Only the reconciliation
// goroutine mutates the worker state. A foreground request invalidates
// the attempt under e.mu and can interrupt in-flight pipe I/O.
type standbyRequest struct {
	remote, walk         endpoint
	trim, unload         bool
	remoteDone, walkDone bool
	retry                time.Duration
	cancel               context.CancelFunc // protected by e.mu
}

func (e *Engine) cancelStandbyLocked() {
	if e.parked && e.idleHeap != nil {
		e.idleHeap.Resume()
	}
	if s := e.standby; s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		e.standby = nil
	}
}

// Reconcile a configuration or capability change, then restore the
// previous idle state unless the user starts searching.
func (e *Engine) interruptStandbyLocked() {
	e.cancelStandbyLocked()
	e.idleRequested = e.idleRequested || e.parked || e.temporary != nil
	e.stopTemporaryWakeLocked()
	e.parked = false
}

type sessionControl func(context.Context, int, sessionRequest) (sessionReply, error)

func (s *standbyRequest) pause(ctx context.Context, ep endpoint) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if ep.pid == 0 || ep.pipe == "" {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	res, err := ep.call(ctx, request{Command: "info", MenuStandby: true, MenuIdle: s.trim && !s.unload})
	if err != nil {
		return false, err
	}
	return res.MenuStandby && (!s.unload || !res.MenuBusy && !res.MenuWriting && !res.Loading), nil
}

func controllerRetired(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, errPipeOwnerChanged)
}

// The controller may replace a failed NTFS process between the last
// search and standby. Ask that same controller for its current worker.
// A status request never creates a session, opens a volume or starts replay.
func (s *standbyRequest) pauseRemote(ctx context.Context, control sessionControl) bool {
	if s.remote.controller <= 0 {
		return true
	}
	ok, err := s.pause(ctx, s.remote)
	if err == nil || ctx.Err() != nil {
		return ok
	}
	probe, done := context.WithTimeout(ctx, 2*time.Second)
	reply, err := control(probe, s.remote.controller, sessionRequest{Action: "status"})
	done()
	if controllerRetired(err) {
		// There is no owned session left to notify. A future search
		// rediscovers any controller started after this hide.
		s.remote = endpoint{}
		return true
	}
	if err != nil || reply.ControllerPID != s.remote.controller {
		return false
	}
	if reply.Parked && reply.PID == 0 {
		s.remote = endpoint{controller: s.remote.controller}
		return true
	}
	if reply.Parked || !validPipe(reply.Pipe) || reply.PID <= 0 {
		return false
	}
	next := endpoint{pipe: reply.Pipe, pid: reply.PID, controller: reply.ControllerPID}
	if next == s.remote {
		return false
	}
	s.remote = next
	ok, _ = s.pause(ctx, next)
	return ok
}

// Only an explicit release policy can unload acknowledged idle workers.
// Leave the elevated controller alive to keep the current UAC grant.
func (e *Engine) pauseWorkers(timer *time.Timer, control sessionControl) {
	e.mu.Lock()
	if !e.parked || !e.idleRequested || e.ctx.Err() != nil {
		e.mu.Unlock()
		return
	}
	if e.standby == nil {
		e.standby = &standbyRequest{remote: e.remote, walk: e.walkEndpoint, trim: e.trimIdle, unload: e.unloadIdle}
		if e.temporary != nil {
			// A filename-only query can leave a content worker parked throughout.
			e.standby.walkDone = !e.unloadIdle && e.contentSleeping && e.temporary.sleepingWalk == e.walkEndpoint
			e.stopTemporaryWakeLocked()
		}
	}
	s := e.standby
	ctx, cancel := context.WithCancel(e.ctx)
	s.cancel = cancel
	defer cancel()
	if !s.walkDone && e.walk != nil {
		select {
		case <-e.walk.done:
			s.walkDone = true
		default:
		}
	}
	e.mu.Unlock()

	// Never repeat an acknowledged cleanup. MenuIdle drops the worker's
	// working set and a second request would fault its heap back in.
	if !s.remoteDone {
		s.remoteDone = s.pauseRemote(ctx, control)
	}
	if !s.walkDone {
		s.walkDone, _ = s.pause(ctx, s.walk)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current := func() bool { return e.parked && e.ctx.Err() == nil && e.standby == s }
	if !current() {
		return
	}
	if e.remote.controller != 0 && s.remote.controller == 0 {
		e.managedKey = ""
	}
	e.remote = s.remote
	ok := s.remoteDone && s.walkDone
	if ok && s.unload && s.trim {
		proc := e.walk
		e.walk = nil
		e.walkKey = ""
		e.walkEndpoint = endpoint{}
		e.mu.Unlock()
		proc.stop()
		remote := s.remote
		if remote.controller > 0 && remote.pid > 0 && ctx.Err() == nil {
			ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			reply, err := control(ctx, remote.controller, sessionRequest{Action: "park", WorkerPID: remote.pid})
			cancel()
			ok = err == nil && reply.ControllerPID == remote.controller && reply.Parked && reply.PID == 0
			if controllerRetired(err) {
				remote = endpoint{}
				ok = true
			} else if !ok {
				// A replacement process must acknowledge standby itself before park.
				s.remoteDone = false
			}
		}
		e.mu.Lock()
		if !current() {
			return
		}
		if ok {
			e.remote = endpoint{controller: remote.controller}
			e.managedKey = ""
		}
	}
	s.cancel = nil
	e.idleRequested = !ok
	if ok {
		e.standby = nil
		timer.Stop()
		// Stop the health loop first. Only the final acknowledgement can
		// schedule a collection. A new query cancels the quiet period.
		if e.idleHeap != nil {
			if !s.trim {
				e.idleHeap.Pause()
			} else {
				var trim func() error
				if e.trimWorkingSet {
					trim = platform.TrimProcessWorkingSet
				}
				e.idleHeap.Reclaim(250*time.Millisecond, trim)
			}
		}
		return
	}
	s.retry = min(5*time.Minute, max(30*time.Second, 2*s.retry))
	timer.Reset(s.retry)
}
