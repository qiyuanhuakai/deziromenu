package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// A real ordinary-user stdio process and an isolated index daemon. The source
// intentionally contains an unapproved sibling with the same match.
func TestStdioIndexProjection(t *testing.T) {
	if worker.ElevatedHost() {
		t.Skip("normal user required")
	}
	bin := os.Getenv("DEZIROMENU_TEST_BIN")
	if runtime.GOOS == "windows" && bin == "" {
		t.Skip("set DEZIROMENU_TEST_BIN to the directory with the staged CLI, daemon and SeekFS")
	}
	base, root := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "小范围")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(dir, 0700))
	must(os.WriteFile(filepath.Join(dir, "report.txt"), []byte("needle visible"), 0600))
	must(os.WriteFile(filepath.Join(root, "report-private.txt"), []byte("needle confidential"), 0600))
	if bin == "" {
		bin = t.TempDir()
		if b, e := exec.Command("go", "build", "-o", bin+"/", "../../cmd/deziromenuctl", "../../cmd/deziromenud", "../../cmd/deziromenu-extractor").CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	} else if !filepath.IsAbs(bin) {
		t.Fatal("test binary directory must be absolute")
	}
	paths, e := persistence.ResolvePaths(persistence.PathOptions{PortableDir: base})
	must(e)
	scope, e := capfs.Capture(dir, nil)
	must(e)
	p := mcppolicy.Default()
	p.Roots = []mcppolicy.Root{{ID: uuid.NewString(), Scope: scope, Files: true, Content: true}}
	p.AllowStart = true
	p, e = mcppolicy.Save(paths.StateDir, mcppolicy.Default(), p)
	must(e)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	ctl := filepath.Join(bin, "deziromenuctl")
	if runtime.GOOS == "windows" {
		ctl += ".exe"
	}
	probe := func() error {
		if runtime.GOOS != "windows" {
			_, err := os.Stat(paths.IPCAddress)
			return err
		}
		check, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		conn, err := platform.DialIPC(check, paths.IPCAddress)
		if err == nil {
			_ = conn.Close()
		}
		return err
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "external", Version: "1"}, nil)
	cl, e := c.Connect(ctx, &mcp.CommandTransport{Command: exec.Command(ctl, "--portable", base, "mcp")}, nil)
	must(e)
	defer cl.Close()
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		engine := client.New(client.Options{IPCAddress: paths.IPCAddress, ClientName: "test"})
		defer engine.Close()
		_, _ = engine.DaemonStop(shutdown, "test")
	}()
	run := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		r, e := cl.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		must(e)
		b, _ := json.Marshal(r)
		data := string(b)
		if strings.Contains(data, "private") || strings.Contains(data, "confidential") {
			t.Fatalf("unauthorized row or source %s", data)
		}
		return data, !r.IsError
	}
	if _, ok := run("get_index_status", map[string]any{}); ok {
		t.Fatal("expected unavailable status before search")
	}
	if e := probe(); !os.IsNotExist(e) {
		t.Fatal("status started index")
	}
	run("search_files", map[string]any{"query": "report"})
	if e := probe(); e != nil {
		t.Fatal("authorized search did not start daemon", e)
	}
	command := func(args ...string) string {
		t.Helper()
		b, e := exec.CommandContext(ctx, ctl, append([]string{"--no-start", "--portable", base, "--json"}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return string(b)
	}
	if out := command("sources", "list"); strings.Contains(out, "native_root") {
		t.Fatal("source created by server")
	}
	command("sources", "add", "--content", root)
	for _, v := range [][3]string{{"search_files", "report", "report.txt"}, {"search_content", "needle", "needle visible"}} {
		deadline := time.Now().Add(12 * time.Second)
		for {
			data, ok := run(v[0], map[string]any{"query": v[1], "filters": map[string]any{"extension": ".txt"}})
			if ok && strings.Contains(data, v[2]) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s not ready %s; CLI status %s", v[0], data, command("index", "status"))
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	if _, ok := run("search_files", map[string]any{"query": "report", "filters": map[string]any{"directory": root}}); ok {
		t.Fatal("parent accepted")
	}
	// The connection stays open while the independent daemon disappears.
	// Status must not wake it, even though this policy permits explicit
	// searches to start a new instance.
	command("daemon", "stop")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := probe(); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon socket remains after stop")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if data, ok := run("get_index_status", map[string]any{}); ok || !strings.Contains(data, "INDEX_UNAVAILABLE") {
		t.Fatal("stale backend status", data)
	}
	if err := probe(); !os.IsNotExist(err) {
		t.Fatal("status restarted daemon")
	}

	// Remove content and auto-start. The old client must lose its grants.
	// A new session sees only the remaining tools and fails closed offline.
	namesOnly := p
	namesOnly.Roots = []mcppolicy.Root{p.Roots[0]}
	namesOnly.Roots[0].Content = false
	namesOnly.AllowStart = false
	p, e = mcppolicy.Save(paths.StateDir, p, namesOnly)
	must(e)
	if _, ok := run("search_files", map[string]any{"query": "report"}); ok {
		t.Fatal("old session used changed policy")
	}
	if data, ok := run("search_content", map[string]any{"query": "needle"}); ok || strings.Contains(data, "needle visible") {
		t.Fatal("stale content", data)
	}
	next, err := c.Connect(ctx, &mcp.CommandTransport{Command: exec.Command(ctl, "--portable", base, "mcp")}, nil)
	must(err)
	defer next.Close()
	tools, err := next.ListTools(ctx, nil)
	must(err)
	files := false
	for _, tool := range tools.Tools {
		if tool.Name == "search_files" {
			files = true
		}
		if tool.Name == "search_content" {
			t.Fatal("content is not granted")
		}
	}
	if !files {
		t.Fatal("missing granted search tool")
	}
	cl = next
	if data, ok := run("search_files", map[string]any{"query": "report"}); ok || !strings.Contains(data, "INDEX_UNAVAILABLE") {
		t.Fatal("no-start offline request", data)
	}
	if err := probe(); !os.IsNotExist(err) {
		t.Fatal("unapproved daemon autostart")
	}
	_, e = mcppolicy.Save(paths.StateDir, p, mcppolicy.Default())
	must(e)
	if data, ok := run("search_files", map[string]any{"query": "report"}); ok || !strings.Contains(data, "PERMISSION_REQUIRED") {
		t.Fatal("revocation failed", data)
	}
}
