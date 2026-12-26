package appcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

var (
	errNoProjectTool = errors.New("PROJECT_UNAVAILABLE")
	errImageExists   = errors.New("COPY_EXISTS")
	errInvalidImage  = errors.New("BAD_IMAGE")
)

// Only immutable host state survives a confirmation. The script selects
// an operation, but cannot name a binary, pass arguments or pick a path.
type SelectionReview struct {
	Source, Destination, Tool string
	Options                   command.ImageCopy
}
type selectionOperation struct {
	review            SelectionReview
	scope             capfs.Scope
	expected, program platform.FileIdentity
	image             *capfs.ImagePlan
	exe               model.ExecutableRef
}

func (s *ExtensionSheet) SelectionReview() SelectionReview {
	if s.selectionOp == nil {
		return SelectionReview{}
	}
	return s.selectionOp.review
}

func projectProgram(path string) (platform.FileIdentity, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(real) {
		return platform.FileIdentity{}, errNoProjectTool
	}
	id, e := platform.StatFile(real)
	if e != nil || id.IsDir || id.IsOffline || id.IsSymlink || !id.IdentityStable || !id.Mode.IsRegular() {
		return id, errNoProjectTool
	}
	return id, nil
}

func (c *Core) planSelection(ctx context.Context, s *ExtensionSheet, ids []platform.FileIdentity, out command.Outcome, parent *ExtensionSheet) (*ExtensionSheet, error) {
	if len(s.targets) != 1 || len(ids) != 1 || c.opts.ElevatedHost || c.workers == nil {
		return nil, command.ErrDenied
	}
	it := s.targets[0]
	path, id, err := statLocal(it)
	if err != nil || id != ids[0] {
		return nil, command.ErrStale
	}
	op := &selectionOperation{expected: id, review: SelectionReview{Source: path}}
	protected := capfs.PrivatePaths(c.opts.Paths)
	switch out.Type {
	case "image_copy":
		if id.IsDir || out.ImageCopy == nil || !out.ImageCopy.Valid() {
			return nil, command.ErrDenied
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".png", ".jpg", ".jpeg", ".webp", ".bmp", ".tiff", ".tif", ".gif":
		default:
			return nil, command.ErrUnsupported
		}
		op.review.Options = *out.ImageCopy
		op.image, err = capfs.PlanImage(ctx, path, id, op.review.Options, protected)
		if errors.Is(err, os.ErrExist) {
			return nil, errImageExists
		}
		if err != nil {
			return nil, err
		}
		op.review.Destination = op.image.Destination()
	case "project":
		if it.Kind != model.ItemKindFolder || !id.IsDir || !command.ValidLabel(path, 32768) {
			return nil, command.ErrDenied
		}
		op.scope, err = capfs.Capture(path, protected)
		if err != nil || !op.scope.Directory {
			return nil, command.ErrDenied
		}
		op.review.Tool = out.ProjectTool
		op.exe, err = projectExecutable(out.ProjectTool, path)
		if err != nil {
			return nil, err
		}
		op.review.Destination = op.exe.Path
		op.program, err = projectProgram(op.exe.Path)
		if err != nil {
			return nil, err
		}
	default:
		return nil, command.ErrDenied
	}
	return &ExtensionSheet{Page: "selection_preview", Plugin: s.Plugin, Descriptor: s.Descriptor, selectionOp: op, parent: parent}, nil
}

func (c *Core) applySelectionLocked(s *ExtensionSheet) error {
	op := s.selectionOp
	if c.panelHidden || s.Page != "selection_preview" || op == nil || c.opts.ElevatedHost {
		return command.ErrDenied
	}
	cap := "project.open"
	if op.image != nil {
		cap = "fs.image_copy"
	}
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		var runErr error
		err := c.extensions.ConfirmSelection(ctx, s.Descriptor, cap, func(ctx context.Context) {
			runErr = c.runSelection(ctx, op)
		})
		if err != nil {
			return nil, err
		}
		if runErr != nil {
			return nil, runErr
		}
		return &ExtensionSheet{Page: "result", Plugin: s.Plugin, Descriptor: s.Descriptor, Note: "ext.done", Result: command.Outcome{Type: "detail", Text: op.review.Destination}}, nil
	})
	return nil
}

func (c *Core) runSelection(ctx context.Context, op *selectionOperation) error {
	path := op.review.Source
	id, err := platform.StatFile(path)
	if err != nil || id != op.expected {
		return command.ErrStale
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if op.image != nil {
		if err = op.image.Check(); err == nil {
			var output []byte
			output, err = c.workers.ConvertImage(ctx, path, worker.SourceRevision(id), op.review.Options)
			if err == nil {
				err = op.image.Create(ctx, output)
			}
		}
		if errors.Is(err, os.ErrExist) {
			return errImageExists
		}
		if err != nil && strings.HasPrefix(err.Error(), "INVALID_ARGUMENT") {
			return errInvalidImage
		}
		return err
	}
	if _, err := op.scope.Check(path, capfs.PrivatePaths(c.opts.Paths)); err != nil {
		return command.ErrStale
	}
	program, err := projectProgram(op.exe.Path)
	if err != nil || program != op.program {
		return command.ErrStale
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ref := op.exe
	entry := model.AppEntry{SourceKind: model.AppSourceManual, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &ref}}
	if err := c.desktop.LaunchApp(ctx, entry); err != nil {
		return errNoProjectTool
	}
	return nil
}
