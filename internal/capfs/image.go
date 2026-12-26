package capfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
)

// ImageData is used only by the native image worker. It returns no file
// handles to a script and checks the exact source before and after reading.
func ImageData(ctx context.Context, path string, expected platform.FileIdentity) ([]byte, error) {
	if expected.IsDir || !expected.SizeKnown || expected.SizeBytes <= 0 || expected.SizeBytes > 16<<20 {
		return nil, command.ErrLimit
	}
	s, e := Capture(path, nil)
	if e != nil || s.Identity != identity(expected) {
		return nil, command.ErrStale
	}
	f, _, e := s.open(path, nil)
	if e != nil {
		return nil, command.ErrStale
	}
	defer f.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !sameObject(f, expected) || !singleLink(f) {
		return nil, command.ErrStale
	}
	b := make([]byte, int(expected.SizeBytes))
	if _, e = io.ReadFull(f, b); e != nil {
		return nil, command.ErrStale
	}
	if id, e := safeStat(path); e != nil || id != expected || !singleLink(f) {
		return nil, command.ErrStale
	}
	return b, ctx.Err()
}

type ImagePlan struct {
	item      renameItem
	protected []string
}

func (p *ImagePlan) Destination() string {
	return filepath.Join(p.item.parent.Root, p.item.request.Name)
}

func PlanImage(ctx context.Context, path string, id platform.FileIdentity, o command.ImageCopy, protected []string) (*ImagePlan, error) {
	if !o.Valid() {
		return nil, command.ErrInvalid
	}
	suffix := "-copy"
	if o.Edge != 0 {
		suffix = "-" + strconv.Itoa(o.Edge) + "px"
	}
	ext := ".png"
	if o.Format == "jpeg" {
		ext = ".jpg"
	}
	leaf := filepath.Base(path)
	name := strings.TrimSuffix(leaf, filepath.Ext(leaf)) + suffix + ext
	plan, err := PlanRenames(ctx, []Proposal{{Path: path, Name: name, Expected: id}}, protected)
	if err != nil {
		return nil, err
	}
	switch plan.entries[0].status {
	case "ready":
		return &ImagePlan{item: plan.entries[0], protected: plan.protected}, nil
	case "conflict":
		return nil, os.ErrExist
	case "changed":
		return nil, command.ErrStale
	default:
		return nil, command.ErrDenied
	}
}

func (p *ImagePlan) Check() error {
	switch p.item.check(p.protected) {
	case "ready":
		return nil
	case "conflict":
		return os.ErrExist
	case "changed":
		return command.ErrStale
	default:
		return command.ErrDenied
	}
}

// Create only after the entire image has been encoded and validated. Use
// create-new in the verified directory. Never truncate or follow an entry.
func (p *ImagePlan) Create(ctx context.Context, data []byte) error {
	if len(data) == 0 || len(data) > 16<<20 {
		return command.ErrLimit
	}
	if err := p.Check(); err != nil {
		return err
	}
	e := p.item
	parent, _, err := e.parent.open(e.parent.Root, p.protected)
	if err != nil {
		return command.ErrStale
	}
	defer parent.Close()
	dir, err := os.OpenRoot(e.parent.Root)
	if err != nil {
		return command.ErrStale
	}
	defer dir.Close()
	a, err := parent.Stat()
	if err != nil {
		return command.ErrStale
	}
	if b, err := dir.Stat("."); err != nil || !os.SameFile(a, b) {
		return command.ErrStale
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := e.request.Name
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return os.ErrExist
	}
	if err != nil {
		return command.ErrDenied
	}
	created, statErr := f.Stat()
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if current, check := dir.Lstat(name); statErr == nil && check == nil && os.SameFile(current, created) {
			_ = dir.Remove(name)
		}
		return command.ErrDenied
	}
	return nil
}
