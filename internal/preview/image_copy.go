package preview

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"golang.org/x/image/draw"
)

type imageBuffer struct{ bytes.Buffer }

func (b *imageBuffer) Write(p []byte) (int, error) {
	if len(p) > worker.MaxImageOutput-b.Len() {
		return 0, command.ErrLimit
	}
	return b.Buffer.Write(p)
}

func convertImage(ctx context.Context, j worker.Job, send worker.Broker) (worker.Result, error) {
	var zero worker.Result
	o := j.ImageCopy
	if o == nil || !o.Valid() || send == nil {
		return zero, command.ErrInvalid
	}
	id, err := platform.StatFile(j.File)
	if err != nil || id.IsOffline || id.IsSymlink || id.IsDir || worker.SourceRevision(id) != j.Revision {
		return zero, command.ErrStale
	}
	input, err := capfs.ImageData(ctx, j.File, id)
	if err != nil {
		return zero, err
	}
	cfg, codec, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return zero, command.ErrInvalid
	}
	if cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width > 16000000/cfg.Height {
		return zero, command.ErrLimit
	}
	src, format, err := image.Decode(bytes.NewReader(input))
	if err != nil || format != codec || src.Bounds().Empty() || src.Bounds().Dx() > cfg.Width || src.Bounds().Dy() > cfg.Height {
		return zero, command.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	longest := max(w, h)
	if o.Edge > 0 {
		w, h = max(1, (w*o.Edge+longest/2)/longest), max(1, (h*o.Edge+longest/2)/longest)
	}
	target := src
	if o.Edge > 0 && o.Edge != longest || o.Format == "jpeg" {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		op := draw.Src
		if o.Format == "jpeg" {
			draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
			op = draw.Over
		}
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), op, nil)
		target = dst
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	output := &imageBuffer{}
	switch o.Format {
	case "png":
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		err = encoder.Encode(output, target)
	case "jpeg":
		q := o.Quality
		if q == 0 {
			q = 90
		}
		err = jpeg.Encode(output, target, &jpeg.Options{Quality: q})
	}
	if err != nil {
		return zero, command.ErrLimit
	}
	if after, e := platform.StatFile(j.File); e != nil || id != after {
		return zero, command.ErrStale
	}
	for output.Len() > 0 {
		data := base64.StdEncoding.EncodeToString(output.Next(worker.ImageChunk))
		if _, err = send(ctx, worker.Call{Capability: "image.chunk", Args: []any{data}}); err != nil {
			return zero, err
		}
	}
	return worker.Result{Outcome: command.Outcome{Type: "executed"}}, nil
}
