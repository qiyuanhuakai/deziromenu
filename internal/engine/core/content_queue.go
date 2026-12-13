package core

import (
	"context"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// A contentTask keeps its paths, policy and FileRef alive. Bound both the
// count and approximate live bytes. A single large path can always progress.
const maxQueuedDocuments = 2048

func taskBytes(t contentTask) int64 {
	return int64(1024 + len(t.nativePath) + len(t.fileRef.CurrentNativePath) + len(t.fileRef.CurrentNativePathBytes))
}

func (e *Engine) enqueueContentTask(t contentTask) { e.queueDocument(e.ctx, t) }

// A background producer waits outside the engine and snapshot locks when the
// worker is behind. An interactive repair is bounded by its query context.
func (e *Engine) queueDocument(ctx context.Context, t contentTask) bool {
	for ctx.Err() == nil && e.ctx.Err() == nil {
		e.taskMu.Lock()
		prev, replaced := e.taskQueue[t.entryOpaqueID]
		if !replaced && len(e.taskQueue) > 0 && (len(e.taskQueue) >= maxQueuedDocuments ||
			e.taskLogSize+taskBytes(t) > e.limits.TaskLogBudgetBytes) {
			if e.taskSpace == nil {
				e.taskSpace = make(chan struct{})
			}
			space := e.taskSpace
			e.taskMu.Unlock()
			select {
			case <-e.ctx.Done():
				return false
			case <-ctx.Done():
				return false
			case <-space:
				if !e.taskStillValid(t) {
					return false
				}
				continue
			}
		}
		if replaced {
			if t.policyRevision < prev.policyRevision || t.contentEpoch < prev.contentEpoch {
				e.taskMu.Unlock()
				return true
			}
			e.taskLogSize -= taskBytes(prev)
			e.queuedPerSource[prev.sourceID]--
		} else {
			e.taskOrder = append(e.taskOrder, t.entryOpaqueID)
		}
		e.queuedPerSource[t.sourceID]++
		e.taskLogSize += taskBytes(t)
		e.taskQueue[t.entryOpaqueID] = t
		e.notifyTaskWorkerLocked()
		e.taskMu.Unlock()
		return true
	}
	return false
}

func (e *Engine) pendingDocuments(sourceID string) int64 {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	n := e.queuedPerSource[sourceID]
	if e.activeContentSource == sourceID {
		n++
	}
	return n
}

func (e *Engine) notifyTaskWorkerLocked() {
	select {
	case e.taskSignal <- struct{}{}:
	default:
	}
}
func (e *Engine) notifyTaskSpaceLocked() {
	if e.taskSpace != nil {
		close(e.taskSpace)
		e.taskSpace = nil
	}
}

// A streaming producer temporarily running out of work must not cause a
// separate content shard write for every file. Flush on completion, or at
// the pending text limit, whichever comes first.
func (e *Engine) beginContentBatch() func() {
	e.taskMu.Lock()
	e.contentProducers++
	e.taskMu.Unlock()
	return func() {
		e.taskMu.Lock()
		e.contentProducers--
		e.notifyTaskWorkerLocked()
		e.taskMu.Unlock()
	}
}

func (e *Engine) clearContentQueue() {
	e.taskMu.Lock()
	clear(e.taskQueue)
	clear(e.queuedPerSource)
	e.taskOrder = nil
	e.taskLogSize = 0
	e.notifyTaskSpaceLocked()
	e.taskMu.Unlock()
}
func (e *Engine) dropQueuedTasksForSource(sourceID string) {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	kept := e.taskOrder[:0]
	for _, id := range e.taskOrder {
		t, ok := e.taskQueue[id]
		if !ok {
			continue
		}
		if t.sourceID == sourceID {
			delete(e.taskQueue, id)
			e.taskLogSize -= taskBytes(t)
		} else {
			kept = append(kept, id)
		}
	}
	delete(e.queuedPerSource, sourceID)
	clear(e.taskOrder[len(kept):])
	e.taskOrder = kept
	e.notifyTaskSpaceLocked()
}
func (e *Engine) popContentTask() (contentTask, bool) {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	for len(e.taskOrder) > 0 {
		id := e.taskOrder[0]
		e.taskOrder[0] = ""
		e.taskOrder = e.taskOrder[1:]
		if t, ok := e.taskQueue[id]; ok {
			delete(e.taskQueue, id)
			e.queuedPerSource[t.sourceID]--
			e.activeContentSource = t.sourceID
			e.taskLogSize -= taskBytes(t)
			e.contentBusy = true
			e.notifyTaskSpaceLocked()
			return t, true
		}
	}
	return contentTask{}, false
}

// Compare full-precision metadata when supplied by the filesystem. A
// filename shard stores millisecond precision and has no ctime.
func (e *Engine) needsDocument(entryID string, version model.FileVersion, cm ContentEffectiveMatch, epoch uint64) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	doc := e.contentDocs[entryID]
	return doc == nil || !documentCurrent(doc, cm, epoch) ||
		doc.Status == model.ContentStatusStale ||
		doc.SourceVersion.SizeBytes != version.SizeBytes ||
		!modTimeEqualMS(doc.SourceVersion.ModTimeUnixNano, version.ModTimeUnixNano) ||
		version.ChangeTimeUnixNano != 0 && doc.SourceVersion.ChangeTimeUnixNano != 0 &&
			version.ChangeTimeUnixNano != doc.SourceVersion.ChangeTimeUnixNano
}

func documentTask(ref model.FileRef, cm ContentEffectiveMatch, revision, epoch uint64) contentTask {
	return contentTask{entryOpaqueID: ref.OpaqueEntryID, fileRef: ref, nativePath: ref.CurrentNativePath, allowedRoot: cm.AllowedRoot,
		sourceID: cm.Source.SourceID, sourceIncarnation: cm.Source.Incarnation,
		policyRevision: revision, contentEpoch: epoch, profileHash: cm.ProfileHash, policy: cm.Source.ContentPolicy}
}
