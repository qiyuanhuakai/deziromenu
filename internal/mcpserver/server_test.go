package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStdio(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "deziromenuctl")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", path, "../../cmd/deziromenuctl").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	s, err := c.Connect(ctx, &mcp.CommandTransport{Command: exec.Command(path, "--portable", tmp, "mcp")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tools, err := s.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) < 2 {
		t.Fatal(tools, err)
	}
	r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "get_version", Arguments: map[string]any{}})
	if err != nil || r.IsError {
		t.Fatal(r, err)
	}
	if info, ok := r.StructuredContent.(map[string]any); !ok || info["app_version"] != model.AppVersion {
		t.Fatal(r.StructuredContent)
	}
	dead, stop := context.WithCancel(ctx)
	stop()
	if _, err = s.CallTool(dead, &mcp.CallToolParams{Name: "get_version"}); err == nil {
		t.Fatal("canceled request succeeded")
	}
}
