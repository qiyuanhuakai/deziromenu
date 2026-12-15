// Package textui is linked by the launcher only.
package textui

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

var ErrUnavailable = errors.New("TEXT_ACTION_UNAVAILABLE")

func Read(ctx context.Context, limit int) (string, error) {
	if ctx.Err() != nil || limit <= 0 || limit > 64<<10 {
		return "", ErrUnavailable
	}
	b, e := mygo.Clipboard.ReadFormat(transfer.Text)
	if e != nil || len(b) > limit || !utf8.Valid(b) || ctx.Err() != nil {
		return "", ErrUnavailable
	}
	return string(b), nil
}
func Write(ctx context.Context, text string, private bool) error {
	if ctx.Err() != nil || len(text) > 64<<10 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return ErrUnavailable
	}
	return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: private})
}
func Open(ctx context.Context, s string) error {
	u, e := url.Parse(s)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || !utf8.ValidString(s) || len(s) > 16384 || strings.ContainsRune(s, '\\') || strings.IndexFunc(s, unicode.IsControl) >= 0 || (u.Scheme != "https" && u.Scheme != "http") || ctx.Err() != nil {
		return ErrUnavailable
	}
	if mygo.Shell.OpenExternal(s) != nil {
		return ErrUnavailable
	}
	return nil
}

func CopyForPaste(ctx context.Context, text string, private bool) (func() bool, error) {
	if ctx.Err() != nil || len(text) > 64<<10 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, ErrUnavailable
	}
	var released atomic.Bool
	err := mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: private, OnRelease: func() { released.Store(true) }})
	return func() bool { return !released.Load() }, err
}
