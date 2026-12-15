package appcore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const ActionPreview ActionType = "preview"

// PreviewProvider.Supports examines metadata only. Neither a plugin nor a file
// reader can be started while matching a selection.
type PreviewDescriptor struct{ ID, Title string }
type FileMetadata struct {
	Name, Extension string
	Folder          bool
}
type PreviewProvider interface {
	Describe() PreviewDescriptor
	Supports(FileMetadata) bool
	Preview(context.Context, worker.Job) (*worker.Preview, error)
}
type nativePreview struct{ s *worker.Supervisor }

func (n nativePreview) Describe() PreviewDescriptor {
	return PreviewDescriptor{"core.preview", "DeziroMenu"}
}
func (n nativePreview) Supports(meta FileMetadata) bool { return meta.Name != "" }
func (n nativePreview) Preview(ctx context.Context, job worker.Job) (*worker.Preview, error) {
	result, err := n.s.Run(ctx, "preview", job, nil)
	return result.Preview, err
}
func (c *Core) previewProvider(meta FileMetadata) PreviewProvider { return nativePreview{c.workers} }

// A file can change without changing its result ID (a path-based key).
// Compare the indexed revision without doing any filesystem I/O on ticks.
type previewKey struct {
	id, path, object string
	kind             model.SearchItemKind
	version          model.FileVersion
	unavailable      bool
}

func previewTarget(it model.SearchItem, path string) previewKey {
	k := previewKey{id: it.ResultID, path: path, kind: it.Kind, unavailable: it.Stale || it.Offline || it.Unavailable}
	if ref := it.TargetRef.FileRef; ref != nil {
		k.object = ref.OpaqueObjectID
		k.version = ref.FileVersion
		k.unavailable = k.unavailable || ref.IsOffline || ref.IsSymlink
	}
	if !k.version.SizeKnown && it.SizeBytes != nil {
		k.version.SizeKnown = true
		k.version.SizeBytes = *it.SizeBytes
	}
	if k.version.ModTimeUnixNano == 0 && it.ModTime != nil {
		k.version.ModTimeUnixNano = it.ModTime.UnixNano()
	}
	return k
}

type previewState struct {
	provider PreviewProvider
	key      previewKey
	seq      uint64
	stop     context.CancelFunc
	timer    *time.Timer
	folder   bool
}

// Preview data is immutable and excluded from all persistent snapshots and IPC.
type PreviewPanel struct {
	Target, Path, Plugin string
	Folder               bool
	Data                 *worker.Preview
	Error                string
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
	var provider PreviewProvider
	if a.Extension.ID != "" {
		_, d, e := c.itemExtensionLocked(a.Extension, item, true)
		if e != nil {
			return e
		}
		provider = pluginPreview{c, item, d, string(c.vm.ActiveLocale)}
	}
	c.cancelPreviewLocked()
	c.preview.provider = provider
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
	key := previewTarget(it, path)
	if s.key == key {
		return
	}
	if s.key.id != "" {
		replaced := s.key.id == key.id && (s.key.path != key.path || s.key.object != "" && s.key.object != key.object)
		c.cancelPreviewLocked()
		if replaced {
			// A new object at the old path needs a fresh explicit action.
			return
		}
	}
	s.key = key
	seq, list, provider := s.seq, s.folder, s.provider
	c.vm.Preview = &PreviewPanel{Target: it.ResultID, Path: path, Folder: it.Kind == model.ItemKindFolder}
	if key.unavailable {
		c.vm.Preview.Error = "unavailable"
		return
	}
	if provider != nil {
		c.vm.Preview.Plugin = provider.Describe().ID
	}
	ctx, cancel := context.WithTimeout(c.loopCtx, 5500*time.Millisecond)
	s.stop = cancel
	s.timer = time.AfterFunc(160*time.Millisecond, func() {
		defer cancel()
		data, err := c.loadPreview(ctx, it, list, provider)
		if !errors.Is(ctx.Err(), context.Canceled) {
			c.emitInternal(internalEvent{kind: evPreview, previewSeq: seq, previewData: data, err: err})
		}
	})
}

func (c *Core) loadPreview(ctx context.Context, it model.SearchItem, list bool, provider PreviewProvider) (*worker.Preview, error) {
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
		meta := FileMetadata{Name: filepath.Base(m.path), Extension: strings.ToLower(filepath.Ext(m.path)), Folder: it.Kind == model.ItemKindFolder}
		if provider == nil {
			provider = c.previewProvider(meta)
		}
		if !provider.Supports(meta) {
			return nil, command.ErrUnsupported
		}
		return provider.Preview(ctx, worker.Job{File: m.path, Revision: m.rev, Folder: list})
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
		if p.Plugin != "" && ev.err != nil {
			p.Error = extensionError(ev.err)
		}
	}
	c.vm.Preview = &p
	return true
}
