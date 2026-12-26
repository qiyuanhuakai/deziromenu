package preview_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
)

func TestImageCopiesIsolated(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "临时 图片.png")
	w := worker.New(workertest.Build(t))
	t.Cleanup(w.Close)
	src := image.NewNRGBA(image.Rect(0, 0, 12, 6))
	src.Set(0, 0, color.RGBA{255, 30, 14, 255})
	var raw bytes.Buffer
	if e := png.Encode(&raw, src); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, raw.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	id, e := platform.StatFile(path)
	if e != nil {
		t.Fatal(e)
	}
	rev := worker.SourceRevision(id)
	for _, format := range []string{"png", "jpeg"} {
		opt := command.ImageCopy{Format: format, Edge: 8}
		plan, e := capfs.PlanImage(ctx, path, id, opt, nil)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(plan.Destination()); !os.IsNotExist(e) {
			t.Fatal("created without confirmation")
		}
		data, e := w.ConvertImage(ctx, path, rev, opt)
		if e != nil {
			t.Fatal(e)
		}
		output, got, e := image.Decode(bytes.NewReader(data))
		if e != nil || got != format || output.Bounds().Dx() != 8 || output.Bounds().Dy() != 4 {
			t.Fatal(got, e)
		}
		r, _, _, alpha := output.At(7, 3).RGBA()
		if format == "png" && alpha != 0 || format == "jpeg" && r < 0xf000 {
			t.Fatalf("incorrect transparent region %s: %d %d", format, r, alpha)
		}
		stop, cancel := context.WithCancel(ctx)
		cancel()
		if e = plan.Create(stop, data); !errors.Is(e, context.Canceled) {
			t.Fatal("did not cancel", e)
		}
		if e = plan.Create(ctx, data); e != nil {
			t.Fatal(e)
		}
		if e = plan.Create(ctx, data); !errors.Is(e, os.ErrExist) {
			t.Fatal("overwrote file", e)
		}
		if _, e = capfs.PlanImage(ctx, path, id, opt, nil); !errors.Is(e, os.ErrExist) {
			t.Fatal("collision", e)
		}
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, raw.Bytes()) {
		t.Fatal("source changed")
	}
	opt := command.ImageCopy{Format: "png"}
	plan, e := capfs.PlanImage(ctx, path, id, opt, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("corrupted"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = plan.Create(ctx, raw.Bytes()); !errors.Is(e, command.ErrStale) {
		t.Fatal("source changed", e)
	}
	if _, e = w.ConvertImage(ctx, path, rev, opt); e == nil {
		t.Fatal("stale source")
	}
	current, e := platform.StatFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if result, e := w.ConvertImage(ctx, path, worker.SourceRevision(current), opt); e == nil || len(result) > 0 {
		t.Fatal("invalid image accepted")
	}
	if w.Stats().PreviewPID != 0 {
		t.Fatal("decoder left running")
	}
}
