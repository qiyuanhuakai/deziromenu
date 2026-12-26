package appcore

import (
	"context"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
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
