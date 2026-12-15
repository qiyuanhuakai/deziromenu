// Package mcpserver is a stdio-only projection. Starting the server or listing
// tools has no side effects and does not instantiate either IPC client.
package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const ToolVersion = 1

type Options struct {
	Portable string
}
type capabilities struct {
	Version     int    `json:"tool_version"`
	Transport   string `json:"transport"`
	Permissions string `json:"permissions"`
}

func New(opts Options) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "deziromenu", Version: model.AppVersion}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{}})
	mcp.AddTool(s, &mcp.Tool{Name: "get_version", Description: "Return application and index protocol versions without starting an index."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, model.VersionInfo, error) {
		return nil, model.CurrentVersionInfo(), ctx.Err()
	})
	mcp.AddTool(s, &mcp.Tool{Name: "get_capabilities", Description: "Local transport and authorization policy."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, capabilities, error) {
		return nil, capabilities{ToolVersion, "stdio", "explicit grants only"}, ctx.Err()
	})
	return s
}
func Serve(ctx context.Context, opts Options) error {
	return New(opts).Run(ctx, &mcp.StdioTransport{MaxLineLength: 1 << 20})
}
