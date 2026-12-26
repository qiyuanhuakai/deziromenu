package worker

import (
	"bytes"
	"context"
	"encoding/base64"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

const (
	ImageCopyMethod = "image_copy"
	MaxImageOutput  = 16 << 20
	ImageChunk      = 384 << 10
)

// Collect output over the worker's private pipe. The decoder is given no
// destination path and no clipboard, desktop or filesystem write callback.
func (s *Supervisor) ConvertImage(ctx context.Context, path, revision string, opts command.ImageCopy) ([]byte, error) {
	if !opts.Valid() || revision == "" {
		return nil, command.ErrInvalid
	}
	var mu sync.Mutex
	var output bytes.Buffer
	r, err := s.Run(ctx, ImageCopyMethod, Job{File: path, Revision: revision, ImageCopy: &opts}, func(ctx context.Context, c Call) (any, error) {
		if ctx.Err() != nil || c.Capability != "image.chunk" || len(c.Args) != 1 {
			return nil, command.ErrDenied
		}
		str, ok := c.Args[0].(string)
		if !ok || len(str) > base64.StdEncoding.EncodedLen(ImageChunk) {
			return nil, command.ErrLimit
		}
		data, err := base64.StdEncoding.Strict().DecodeString(str)
		if err != nil || len(data) == 0 || len(data) > ImageChunk {
			return nil, command.ErrInvalid
		}
		mu.Lock()
		defer mu.Unlock()
		if len(data) > MaxImageOutput-output.Len() {
			return nil, command.ErrLimit
		}
		output.Write(data)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	data := output.Bytes()
	if r.Outcome.Type != "executed" || len(data) < 12 {
		return nil, command.ErrInvalid
	}
	if opts.Format == "png" && !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) || opts.Format == "jpeg" && !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return nil, command.ErrInvalid
	}
	return data, nil
}
