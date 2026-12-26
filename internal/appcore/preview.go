package appcore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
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
type nativePreview struct {
	s    *worker.Supervisor
	desc PreviewDescriptor
}

func (n nativePreview) Describe() PreviewDescriptor {
	if n.desc.ID != "" {
		return n.desc
	}
	return PreviewDescriptor{"core.preview", "DeziroMenu"}
}
func (n nativePreview) Supports(meta FileMetadata) bool { return meta.Name != "" }
func (n nativePreview) Preview(ctx context.Context, job worker.Job) (*worker.Preview, error) {
	result, err := n.s.Run(ctx, "preview", job, nil)
	return result.Preview, err
}
func (c *Core) previewProvider(meta FileMetadata) PreviewProvider { return nativePreview{s: c.workers} }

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
	provider               PreviewProvider
	key                    previewKey
	seq                    uint64
	stop                   context.CancelFunc
	timer                  *time.Timer
	folder                 bool
	launchpad              string
	parent                 string
	entryID, entryRevision string
}

// Preview data is immutable and excluded from all persistent snapshots and IPC.
type PreviewPanel struct {
	Target, Path, Plugin    string
	Item                    model.SearchItem
	EntryID, EntryKind      string
	FolderID                string
	Members                 []model.SearchItem
	Detail                  string
	Folder, Native, Private bool
	Data                    *worker.Preview
	Error                   string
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

// launchpadPreview resolves only the current page or the open folder.
// A launch target is presentation metadata, never a file to execute or read.
func launchpadPreview(lp LaunchpadViewModel, key string, includeMembers bool) *PreviewPanel {
	app := func(a AppItemView) *PreviewPanel {
		return &PreviewPanel{Target: a.SearchItem.ResultID, Item: a.SearchItem, Detail: a.SearchItem.DisplayPath, Native: true}
	}
	for _, g := range lp.GridItems {
		if lp.OpenFolderID != "" {
			if g.Folder != nil && g.Folder.Folder.ID == lp.OpenFolderID {
				for _, child := range g.Folder.Apps {
					if child.SearchItem.ResultID == key {
						return app(child)
					}
				}
			}
			continue
		}
		if g.Key() != key {
			continue
		}
		if g.App != nil {
			return app(*g.App)
		}
		if g.Folder != nil {
			f := g.Folder
			p := &PreviewPanel{Target: key, FolderID: f.Folder.ID, Folder: true, Native: true, Item: model.SearchItem{Kind: model.ItemKindFolder, DisplayName: f.Folder.Name}}
			if !includeMembers {
				return p
			}
			p.Members = make([]model.SearchItem, 0, len(f.Apps))
			for _, child := range f.Apps {
				p.Members = append(p.Members, child.SearchItem)
			}
			return p
		}
	}
	return nil
}

func (c *Core) openPreviewLocked(a Action) error {
	if !a.Enabled {
		c.cancelPreviewLocked()
		return nil
	}
	vm := &c.vm
	if c.panelHidden || vm.Modal != ModalNone {
		return command.ErrDenied
	}
	if vm.ActiveView == ViewLibrary && a.Extension.ID == "" {
		e, ok := vm.Library.Find(a.Entry.ID)
		if !ok || e.Revision != a.Entry.Revision || vm.Library.ReadOnly {
			return command.ErrStale
		}
		c.cancelPreviewLocked()
		c.preview.entryID, c.preview.entryRevision = e.ID, e.Revision
		c.preview.folder = a.ItemAction == model.ActionOpen && e.Kind == library.Folder
		vm.Preview = &PreviewPanel{}
		return nil
	}
	if vm.ActiveView != ViewLauncher {
		return command.ErrInvalid
	}
	if vm.Surface == model.SurfaceLaunchpad && a.Extension.ID == "" {
		p := launchpadPreview(vm.Launchpad, a.ResultID, true)
		if p == nil {
			return command.ErrStale
		}
		c.cancelPreviewLocked()
		c.preview.launchpad, c.preview.parent = a.ResultID, vm.Launchpad.OpenFolderID
		vm.Preview = p
		return nil
	}
	id := a.ResultID
	if id == "" {
		id = vm.SelectedResultID
	}
	item, ok := c.findItemByResultIDLocked(id)
	if !ok || (item.Kind != model.ItemKindApp && item.Kind != model.ItemKindCommand && itemPath(item) == "") || vm.Surface != model.SurfaceSearch {
		c.setToastLocked("warning", i18n.T(vm.ActiveLocale, "prv.select"))
		return command.ErrInvalid
	}
	var provider PreviewProvider
	if a.Extension.ID != "" {
		i, cmd, e := c.itemExtensionLocked(a.Extension, []model.SearchItem{item}, true)
		if e != nil {
			return e
		}
		d := i.Descriptor(cmd)
		if cmd.Renderer == "native" {
			provider = nativePreview{s: c.workers, desc: PreviewDescriptor{d.ID, d.Title}}
		} else {
			provider = pluginPreview{c, item, d, string(vm.ActiveLocale)}
		}
	}
	c.cancelPreviewLocked()
	c.preview.provider = provider
	vm.SelectedResultID = id
	c.userMovedSelect = true
	vm.CompactExpanded = true
	vm.Preview = &PreviewPanel{}
	c.preview.folder = a.ItemAction == model.ActionOpen && item.Kind == model.ItemKindFolder
	return nil
}

// Resolve favorites by their saved revision. Ignore all target and body
// fields supplied by the view, including on the second (list folder) action.
func favoritePreviewItem(e library.Entry) model.SearchItem {
	it := model.SearchItem{Kind: model.ItemKindCommand, Provider: "library"}
	if e.Kind == library.File || e.Kind == library.Folder {
		it = fileEntry(e)
	}
	it.ResultID, it.DisplayName, it.IconRef = e.ID, e.Title, e.IconRef
	it.Unavailable = !e.Enabled
	return it
}

// Debounce only after explicit activation. Background updates of an unchanged
// row never restart the timer or the worker.
func (c *Core) syncPreviewLocked() {
	vm, s := &c.vm, &c.preview
	if vm.Preview == nil {
		return
	}
	if c.panelHidden || vm.Modal != ModalNone {
		c.cancelPreviewLocked()
		return
	}
	var it model.SearchItem
	var e library.Entry
	var ok bool
	switch {
	case s.launchpad != "":
		if vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceLaunchpad || vm.Launchpad.OpenFolderID != s.parent || launchpadPreview(vm.Launchpad, s.launchpad, false) == nil {
			c.cancelPreviewLocked()
		}
		return
	case s.entryID != "":
		e, ok = vm.Library.Find(s.entryID)
		if vm.ActiveView != ViewLibrary || !ok || vm.Library.ReadOnly || e.Revision != s.entryRevision {
			c.cancelPreviewLocked()
			return
		}
		it = favoritePreviewItem(e)
	default:
		it, ok = c.findItemByResultIDLocked(vm.SelectedResultID)
		if vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceSearch || !ok {
			c.cancelPreviewLocked()
			return
		}
	}
	path := itemPath(it)
	if path == "" && it.Kind != model.ItemKindApp && it.Kind != model.ItemKindCommand {
		c.cancelPreviewLocked()
		return
	}
	key := previewTarget(it, path)
	if s.key == key {
		return
	}
	if s.key.id != "" {
		replaced := s.key.id == key.id && (s.key.path != key.path || s.key.object != "" && s.key.object != key.object)
		c.cancelPreviewLocked()
		if replaced {
			return
		}
	}
	s.key = key
	seq, list, provider := s.seq, s.folder, s.provider
	p := &PreviewPanel{Target: it.ResultID, Item: it, Path: path, Folder: it.Kind == model.ItemKindFolder, EntryID: e.ID, EntryKind: e.Kind, Native: true}
	vm.Preview = p
	if provider != nil {
		p.Plugin = provider.Describe().ID
		_, p.Native = provider.(nativePreview)
	}
	if e.Private() || (e.ID != "" && !e.Enabled) {
		p.Private = e.Private()
		p.Path, p.Item.NativePath = "", ""
		return
	}
	if key.unavailable {
		p.Error = "unavailable"
		return
	}
	if path == "" {
		p.Detail = it.DisplayPath
		switch e.Kind {
		case library.Quicklink:
			p.Detail = e.Template
		case library.Search:
			if e.Preset != nil {
				p.Detail = e.Preset.Query
			}
		case library.Favorite:
			p.Detail = e.Target
		}
		if e.Kind != library.Snippet {
			return
		}
	}
	ctx, cancel := context.WithTimeout(c.loopCtx, 5500*time.Millisecond)
	s.stop = cancel
	s.timer = time.AfterFunc(160*time.Millisecond, func() {
		defer cancel()
		var data *worker.Preview
		var err error
		if e.Kind == library.Snippet {
			// Show raw template text only. No expansion or clipboard access.
			var text string
			text, err = library.ReadBody(c.opts.Paths.StateDir, e)
			if err == nil {
				data = &worker.Preview{Kind: "text", Text: text, Name: e.Title}
			}
		} else {
			data, err = c.loadPreview(ctx, it, list, provider, e.Identity)
		}
		if !errors.Is(ctx.Err(), context.Canceled) {
			c.emitInternal(internalEvent{kind: evPreview, previewSeq: seq, previewData: data, err: err})
		}
	})
}

func (c *Core) loadPreview(ctx context.Context, it model.SearchItem, list bool, provider PreviewProvider, identity string) (*worker.Preview, error) {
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
			if e == nil && identity != "" && fileIdentity(id, path) != identity {
				e = command.ErrStale
			}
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
