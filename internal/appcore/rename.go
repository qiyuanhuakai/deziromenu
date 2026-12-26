package appcore

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// The UI gets immutable report data only. Neither confirmation nor undo
// accepts a list of paths, Lua code, or new names from a frontend.
func (s *ExtensionSheet) RenameRows() []capfs.RenameRow { return s.rename.Rows() }
func (s *ExtensionSheet) RenameUndo() bool              { return s.rename.Undo() }

func (c *Core) planRenames(ctx context.Context, s *ExtensionSheet, ids []platform.FileIdentity, revisions, names []string, parent *ExtensionSheet) (*ExtensionSheet, error) {
	if len(names) == 0 || len(names) != len(s.targets) || len(ids) != len(names) || len(names) > MaxSelection {
		return nil, command.ErrDenied
	}
	proposals := make([]capfs.Proposal, len(names))
	for n, it := range s.targets {
		if it.Kind != model.ItemKindFile && it.Kind != model.ItemKindContentHit {
			return nil, command.ErrDenied
		}
		proposals[n] = capfs.Proposal{Path: itemPath(it), Name: names[n], Expected: ids[n]}
	}
	plan, err := capfs.PlanRenames(ctx, proposals, capfs.PrivatePaths(c.opts.Paths))
	if err != nil {
		return nil, err
	}
	if parent != nil {
		edit := *parent
		edit.targetVersions = revisions
		parent = &edit
	}
	return &ExtensionSheet{Page: "rename_preview", Plugin: s.Plugin, Descriptor: s.Descriptor, rename: plan, parent: parent}, nil
}

func (c *Core) reviewUndoLocked(s *ExtensionSheet) error {
	if c.panelHidden || c.renameBusy || c.lastRename == nil || (s.Page != "rename_report" && s.Page != "list") {
		return command.ErrDenied
	}
	receipt := c.lastRename
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		p, err := receipt.ReviewUndo(ctx)
		if err != nil {
			return nil, err
		}
		return &ExtensionSheet{Page: "rename_preview", rename: p, parent: s}, nil
	})
	return nil
}

func (c *Core) applyRenameLocked(s *ExtensionSheet) error {
	p := s.rename
	if c.panelHidden || c.renameBusy || s.Page != "rename_preview" || p.Ready() == 0 || c.opts.ElevatedHost {
		return command.ErrDenied
	}
	c.cancelExtensionLocked()
	seq := c.extSeq
	ctx, cancel := context.WithTimeout(c.loopCtx, 30*time.Second)
	c.extCancel = cancel
	c.vm.ExtensionBusy = true
	c.renameBusy = true
	go func() {
		defer cancel()
		reply := &extensionReply{seq: seq, renameJob: true}
		run := func(ctx context.Context) {
			report, undo := p.Apply(ctx)
			reply.next = &ExtensionSheet{Page: "rename_report", rename: report}
			reply.receipt = undo
		}
		var err error
		if p.Undo() {
			run(ctx)
		} else {
			err = c.extensions.ConfirmSelection(ctx, s.Descriptor, "fs.rename", run)
		}
		c.emitInternal(internalEvent{kind: evExtension, extension: reply, err: err})
	}()
	return nil
}

// A successful native rename completes before an indexer receives and
// coalesces its directory events. Keep a short, immutable list of affected
// paths. Never manufacture replacement rows or copy their old identities.
type renameRefresh struct {
	sequence       uint64
	until          time.Time
	moved, targets movedPaths
	retry          time.Duration
}
type movedPaths map[string]struct{}

func (c *Core) afterRenameLocked(plan *capfs.RenamePlan) {
	c.resetRecentsLocked()
	c.suspendedResults = 0
	if c.panelHidden || c.vm.Surface != model.SurfaceSearch || c.vm.ActiveView != ViewLauncher {
		return
	}
	paths, targets := make(movedPaths, plan.Moved()), make(movedPaths, plan.Moved())
	for _, row := range plan.Rows() {
		if row.Status == "done" || row.Status == "unverified" {
			paths[normalizePathKey(row.From)] = struct{}{}
			targets[normalizePathKey(filepath.Join(filepath.Dir(row.From), row.Name))] = struct{}{}
		}
	}
	// The native watcher coalesces for 400ms. SeekFS coalesces for
	// 750ms and spaces back-to-back directory refreshes by at least 2s.
	wait, retry := 550*time.Millisecond, 500*time.Millisecond
	if caps := c.vm.Capabilities.Engine; caps != nil && caps.Platform == "windows" {
		wait, retry = 900*time.Millisecond, 1300*time.Millisecond
	}
	c.renameRefresh = renameRefresh{sequence: c.querySeq + 1, until: c.opts.Now().Add(3 * time.Second), moved: paths, targets: targets, retry: retry}
	// Typing, changing scope or hiding cancels the normal search timer.
	c.recomputeQueryAfterLocked(wait)
}

func (c *Core) recentRenameLocked() renameRefresh {
	if c.renameRefresh.moved != nil && !c.opts.Now().Before(c.renameRefresh.until) {
		c.renameRefresh = renameRefresh{}
	}
	return c.renameRefresh
}

func (m movedPaths) contains(path string) bool {
	if len(m) == 0 {
		return false
	}
	_, ok := m[normalizePathKey(path)]
	return ok
}

// Never mutate a cached batch or the rows of a previous view model.
func (m movedPaths) filter(batch *model.SearchBatch) *model.SearchBatch {
	if len(m) == 0 || batch == nil || batch.Error != nil {
		return batch
	}
	old := func(it model.SearchItem) bool { return m.contains(itemPath(it)) }
	if !slices.ContainsFunc(batch.Items, old) {
		return batch
	}
	b := *batch
	b.Items = slices.DeleteFunc(slices.Clone(batch.Items), old)
	b.Count = model.ResultCount{Shown: len(b.Items), Kind: model.CountUnknown}
	return &b
}

// During a SeekFS refresh the original names can already be gone
// before the replacements are queryable. Recheck at most the automatic
// first page. Never retry subsequent user input or a scroll request.
func (r renameRefresh) recheck(ctx context.Context, engine EngineClient, p protocol.SearchParams, started time.Time, batch *model.SearchBatch) (*model.SearchBatch, error) {
	visible := r.moved.filter(batch)
	if p.QuerySequence != r.sequence || p.Cursor != "" || batch == nil || batch.Error != nil || ctx.Err() != nil {
		return visible, nil
	}
	if visible == batch && (len(batch.Items) >= p.Limit || slices.ContainsFunc(batch.Items, func(it model.SearchItem) bool { return r.targets.contains(itemPath(it)) })) {
		return visible, nil
	}
	delay := r.retry
	if time.Since(started)+delay >= time.Duration(p.DeadlineMS)*time.Millisecond {
		return visible, nil
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
	}
	p.DeadlineMS -= int(time.Since(started).Milliseconds())
	if p.DeadlineMS <= 0 || ctx.Err() != nil {
		return visible, nil
	}
	fresh, err := engine.Search(ctx, p)
	if err != nil || fresh == nil || fresh.Error != nil {
		if len(visible.Items) > 0 {
			return visible, ctx.Err()
		}
		return fresh, err
	}
	return r.moved.filter(fresh), nil
}
