package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
)

type listInput struct {
	Query  string `json:"query,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type commandInput struct {
	Prefix string `json:"prefix,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type listOutput struct {
	Items []menuapi.MCPMetadata `json:"items"`
	Next  int                   `json:"next_offset,omitempty"`
}
type invokeInput struct {
	ID   string         `json:"id"`
	Args map[string]any `json:"args,omitempty"`
}

func (x *service) registerMenu(s *mcp.Server) {
	allowed := map[string]bool{}
	canRun := false
	for _, i := range x.grants.Items {
		allowed[i.Category] = true
		canRun = canRun || i.Execute
	}
	for _, spec := range []struct {
		name, method, desc string
		enabled            bool
	}{
		{"search_apps", "apps.search", "Search visible apps by name.", x.grants.Apps},
		{"list_quicklinks", "quicklinks.list", "List approved link names and IDs without URLs.", allowed[mcppolicy.Links]},
		{"list_snippets", "snippets.list", "List approved snippet names and IDs without bodies.", allowed[mcppolicy.Snippets]},
	} {
		if !spec.enabled {
			continue
		}
		controlled(x, s, spec.name, spec.desc, func(ctx context.Context, _ *mcp.ServerSession, in listInput) (listOutput, error) {
			return x.list(ctx, spec.method, in)
		})
	}
	if allowed[mcppolicy.Commands] {
		controlled(x, s, "list_commands", "List approved commands and argument schemas.", func(ctx context.Context, _ *mcp.ServerSession, in commandInput) (listOutput, error) {
			return x.list(ctx, "commands.list", listInput{Query: in.Prefix, Offset: in.Offset, Limit: in.Limit})
		})
	}
	if canRun {
		controlled(x, s, "invoke_command", "Invoke one explicitly approved command by ID. Never runs a returned action.", func(ctx context.Context, _ *mcp.ServerSession, in invokeInput) (menuapi.MCPExecution, error) {
			var zero menuapi.MCPExecution
			if !command.ValidID(in.ID) {
				return zero, command.ErrInvalid
			}
			b, e := json.Marshal(in.Args)
			if e != nil || len(b) > 96<<10 {
				return zero, command.ErrLimit
			}
			for _, g := range x.grants.Items {
				if g.ID != in.ID || g.Category != mcppolicy.Commands || !g.Execute {
					continue
				}
				r := menuapi.Request{Caller: command.MCP, Method: "commands.invoke", Policy: x.grants.Revision, Command: command.Request{ID: g.ID, Revision: g.Revision, Args: in.Args}}
				out, e := x.menu(ctx, r)
				if e != nil {
					return zero, e
				}
				if out.Execution == nil {
					return zero, command.ErrDenied
				}
				return *out.Execution, nil
			}
			return zero, command.ErrDenied
		})
	}
}
func (x *service) list(ctx context.Context, method string, in listInput) (listOutput, error) {
	var zero listOutput
	n, e := x.limit(in.Limit)
	if e != nil || in.Offset < 0 || !command.ValidText(in.Query, 2048) || method == "apps.search" && strings.TrimSpace(in.Query) == "" {
		return zero, command.ErrInvalid
	}
	v, e := x.menu(ctx, menuapi.Request{Caller: command.MCP, Method: method, Policy: x.grants.Revision, Query: in.Query, Limit: n, Offset: in.Offset})
	if e != nil {
		return zero, e
	}
	if len(v.Entries) > n {
		return zero, command.ErrLimit
	}
	if v.Entries == nil {
		v.Entries = []menuapi.MCPMetadata{}
	}
	return listOutput{Items: v.Entries, Next: v.Next}, nil
}
