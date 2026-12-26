package appcore

import (
	"context"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

// Query callbacks are scoped to an explicitly opened provider page. An edit
// fences the previous session immediately, including all clickable results.
func (c *Core) scheduleQueryLocked(s *ExtensionSheet, args map[string]any) {
	next := *s
	next.Error = ""
	next.Note = ""
	next.Result = command.Outcome{}
	next.Args = args
	c.showExtensionLocked(&next)
	field := s.Descriptor.Args[0]
	if field.Required && (args[field.Name] == nil || args[field.Name] == "") {
		return
	}
	loc := string(c.vm.ActiveLocale)
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		timer := time.NewTimer(180 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		req := command.Request{ID: s.Descriptor.ID, Revision: s.Plugin.Revision, Caller: command.UI, Args: args}
		out, err := c.runPlugin(ctx, extension.Invocation{Request: req, Language: loc})
		if err != nil {
			return nil, err
		}
		if out.Type != "grid" && out.Type != "table" && out.Type != "buttons" && out.Type != "list" && out.Type != "detail" && out.Type != "text" && out.Type != "actions" {
			return nil, command.ErrInvalid
		}
		reply := next
		reply.Result = out
		return &reply, nil
	})
}
