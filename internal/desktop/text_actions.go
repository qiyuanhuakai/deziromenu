package desktop

import "context"

// TextActions exposes only explicit plain-text operations. Implementations
// must never fall back to executing a URL or clipboard payload as a command.
type TextActions interface {
	ReadPlainText(context.Context, int) (string, error)
	WritePlainText(context.Context, string, bool) error
	OpenWeb(context.Context, string) error
}
