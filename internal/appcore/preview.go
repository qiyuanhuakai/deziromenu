package appcore

import (
	"context"
	"errors"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const ActionPreview ActionType = "preview"

type previewState struct {
	key    string
	seq    uint64
	stop   context.CancelFunc
	timer  *time.Timer
	folder bool
}

// Preview data is immutable and excluded from all persistent snapshots and IPC.
type PreviewPanel struct {
	Target, Path string
	Folder       bool
	Data         *worker.Preview
	Error        string
}

func (c *Core) cancelPreviewLocked() {
	s := &c.preview
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	*s = previewState{seq: s.seq + 1}
	c.vm.Preview = nil
}
func (c *Core) openPreviewLocked(a Action) error {
	if !a.Enabled {
		c.cancelPreviewLocked()
		return nil
	}
	id := a.ResultID
	if id == "" {
		id = c.vm.SelectedResultID
	}
	item, ok := c.findItemByResultIDLocked(id)
	if !ok || !fileKind(item.Kind) || itemPath(item) == "" || c.panelHidden || c.vm.Surface != model.SurfaceSearch || c.vm.ActiveView != ViewLauncher {
		c.setToastLocked("warning", i18n.T(c.vm.ActiveLocale, "prv.select"))
		return command.ErrInvalid
	}
	c.cancelPreviewLocked()
	c.vm.SelectedResultID = id
	c.userMovedSelect = true
	c.vm.CompactExpanded = true
	c.vm.Preview = &PreviewPanel{}
	c.preview.folder = a.ItemAction == model.ActionOpen && item.Kind == model.ItemKindFolder
	return nil
}

// Debounce only after explicit activation. Background updates of an unchanged
// row never restart the timer or the worker.
func (c *Core) syncPreviewLocked() {
	if c.vm.Preview == nil {
		return
	}
	it, ok := c.findItemByResultIDLocked(c.vm.SelectedResultID)
	path := itemPath(it)
	if c.panelHidden || c.vm.ActiveView != ViewLauncher || c.vm.Surface != model.SurfaceSearch || c.vm.CommandMode || !ok || !fileKind(it.Kind) || path == "" {
		c.cancelPreviewLocked()
		return
	}
	s := &c.preview
	key := it.ResultID + "\x00" + path
	if s.key == key {
		return
	}
	if s.key != "" {
		c.cancelPreviewLocked()
	}
	s.key = key
	seq, list := s.seq, s.folder
	c.vm.Preview = &PreviewPanel{Target: it.ResultID, Path: path, Folder: it.Kind == model.ItemKindFolder}
	ctx, cancel := context.WithTimeout(c.loopCtx, 5500*time.Millisecond)
	s.stop = cancel
	s.timer = time.AfterFunc(160*time.Millisecond, func() {
		defer cancel()
		data, err := c.loadPreview(ctx, it, list)
		if !errors.Is(ctx.Err(), context.Canceled) {
			c.emitInternal(internalEvent{kind: evPreview, previewSeq: seq, previewData: data, err: err})
		}
	})
}

func (c *Core) loadPreview(ctx context.Context, it model.SearchItem, list bool) (*worker.Preview, error) {
	// Bound pending metadata checks on unresponsive removable and network volumes.
	type meta struct {
		path, rev string
		err       error
	}
	ch := make(chan meta, 1)
	select {
	case c.probes <- struct{}{}:
		go func() {
			defer func() { <-c.probes }()
			path, id, e := statLocal(it)
			ch <- meta{path, worker.SourceRevision(id), e}
		}()
	default:
		return nil, command.ErrLimit
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case m := <-ch:
		if m.err != nil {
			return nil, m.err
		}
		result, err := c.workers.Run(ctx, "preview", worker.Job{File: m.path, Revision: m.rev, Folder: list}, nil)
		return result.Preview, err
	}
}
func (c *Core) finishPreviewLocked(ev internalEvent) bool {
	if c.vm.Preview == nil || c.preview.seq != ev.previewSeq {
		return false
	}
	p := *c.vm.Preview
	p.Data = ev.previewData
	if ev.err != nil || p.Data == nil {
		p.Error = "unavailable"
	}
	c.vm.Preview = &p
	return true
}
