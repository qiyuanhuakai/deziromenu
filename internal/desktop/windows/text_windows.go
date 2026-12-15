package windows

import (
	"context"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/textui"
)

func (p *Port) ReadPlainText(ctx context.Context, limit int) (string, error) {
	if !p.opts.UseMyGoRuntime {
		return "", textui.ErrUnavailable
	}
	return textui.Read(ctx, limit)
}
func (p *Port) WritePlainText(ctx context.Context, text string, private bool) error {
	if !p.opts.UseMyGoRuntime {
		return textui.ErrUnavailable
	}
	return textui.Write(ctx, text, private)
}
func (p *Port) OpenWeb(ctx context.Context, s string) error {
	if !p.opts.UseMyGoRuntime {
		return textui.ErrUnavailable
	}
	return textui.Open(ctx, s)
}

func (p *Port) CopyForPaste(ctx context.Context, text string, private bool) (func() bool, error) {
	if !p.opts.UseMyGoRuntime {
		return nil, textui.ErrUnavailable
	}
	return textui.CopyForPaste(ctx, text, private)
}
