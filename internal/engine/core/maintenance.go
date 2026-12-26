package core

import (
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// A signal only means a deadline may have been added. The state under
// the engine locks remains authoritative, even if signals coalesce.
func (e *Engine) wakeMaintenance() {
	select {
	case e.maintenanceWake <- struct{}{}:
	default:
	}
}

func (e *Engine) deferOverflowLocked(sr *sourceRuntime) {
	if sr.overflowPending {
		return
	}
	sr.overflowPending = true
	sr.overflowDue = time.Now().Add(e.debounceWindow)
	e.wakeMaintenance()
}

func (sr *sourceRuntime) overflowDeadline() time.Time {
	if until := sr.lastFullScan.Add(minOverflowRescanCooldown); until.After(sr.overflowDue) {
		return until
	}
	return sr.overflowDue
}

// No ticker while the catalog is idle. Searches extend an armed deadline
// without a channel send on every keystroke. A dirty overlay, a deferred
// overflow and the first search after a trim can each wake the loop.
func (e *Engine) deltaCompactionLoop() {
	defer e.wg.Done()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for e.ctx.Err() == nil {
		deadline := e.maintain(time.Now())
		var elapsed <-chan time.Time
		if !deadline.IsZero() {
			timer.Reset(time.Until(deadline))
			elapsed = timer.C
		} else {
			timer.Stop()
		}
		select {
		case <-e.ctx.Done():
			return
		case <-e.maintenanceWake:
		case <-elapsed:
		}
	}
}

func (e *Engine) maintain(now time.Time) time.Time {
	var next time.Time
	consider := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	// Only retry if something is actually due but a reader or scan holds it.
	retry := now.Add(min(time.Second, max(25*time.Millisecond, e.idleTrimDelay/2)))
	type pending struct {
		id  string
		inc uint64
	}
	var work []pending
	e.mu.Lock()
	for id, sr := range e.sources {
		if !sr.overflowPending || sr.status.State == model.SourceStatePaused {
			continue
		}
		if due := sr.overflowDeadline(); due.After(now) {
			consider(due)
		} else if sr.scanning {
			consider(retry)
		} else {
			sr.overflowPending = false
			work = append(work, pending{id, sr.source.Incarnation})
		}
	}
	e.mu.Unlock()
	for _, job := range work {
		e.inFlightScans.Add(1)
		e.scanAndReconcileSource(job.id, job.inc, "overflow_reconcile_"+job.id, false)
		e.inFlightScans.Add(-1)
	}
	e.deltaMu.RLock()
	dirty := e.delta.dirtyCount > 0 && !e.delta.lastDirty.IsZero()
	due := e.delta.lastDirty.Add(e.deltaCompactQuiet)
	e.deltaMu.RUnlock()
	if dirty {
		switch {
		case due.After(now):
			consider(due)
		case e.inFlightScans.Load() > 0:
			consider(retry)
		default:
			if err := e.compactDeltaToBase(); err != nil {
				consider(time.Now().Add(30 * time.Second))
			} else {
				// A concurrent change may have survived publication.
				if e.hasPendingDelta() {
					consider(time.Now().Add(e.deltaCompactQuiet))
				}
			}
		}
	}
	if !e.idleTrimDone.Load() {
		stamp := e.lastActivityUnix.Load()
		if stamp != 0 {
			due := time.Unix(0, stamp).Add(e.idleTrimDelay)
			if due.After(now) {
				consider(due)
			} else if cur, old := e.ActiveSnapshotReaders(); cur > 0 || old > 0 || e.inFlightScans.Load() > 0 || e.hasActiveContentWork() {
				consider(retry)
			} else if e.idleTrimDone.CompareAndSwap(false, true) {
				// A search between reading the timestamp and claiming the trim
				// extends it, even if the engine had not gone to sleep yet.
				if e.lastActivityUnix.Load() != stamp {
					e.idleTrimDone.Store(false)
					e.wakeMaintenance()
				} else {
					_, _ = e.TrimMemoryWithParams(e.ctx, protocol.MemoryTrimParams{ClearCaches: true, TrimWorkingSet: true})
					e.idleTrimCount.Add(1)
				}
			}
		}
	}
	return next
}
