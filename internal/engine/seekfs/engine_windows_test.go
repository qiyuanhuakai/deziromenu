package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/internal/searchcheck"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"golang.org/x/sys/windows"
)

func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	until := time.Now().Add(15 * time.Second)
	for time.Now().Before(until) {
		if fn() {
			return
		}
		time.Sleep(125 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}
func tempPaths(t *testing.T, base string) persistence.Paths {
	t.Helper()
	p, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: base})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureAllDirs(); err != nil {
		t.Fatal(err)
	}
	return p
}
func buildService(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "seekfs.exe")
	cmd := exec.Command("go", "run", "./scripts/build_seekfs.go", "-check-service", "-out", exe)
	cmd.Dir = filepath.Join("..", "..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seekfs build: %v\n%s", err, out)
	}
	return exe
}
func writeDoc(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRealSeekFSWalkService(t *testing.T) {
	exe := buildService(t)
	t.Run("ranking across service pages", func(t *testing.T) { checkFilenameRanking(t, exe) })
	t.Run("independent content policies", func(t *testing.T) { checkSeparatePolicies(t, exe) })
	t.Run("names only offline updates", func(t *testing.T) { checkNameCacheRestart(t, exe) })
	t.Run("repair damaged database", func(t *testing.T) { checkCacheRecovery(t, exe) })
	t.Run("empty service and control", func(t *testing.T) { checkPrivateService(t, exe) })
	root := t.TempDir()
	// Put all service databases and its log under the watched tree, exactly
	// the case that used to cause an endless series of self-induced scans.
	paths := tempPaths(t, filepath.Join(root, "appdata"))
	documents := filepath.Join(root, "documents")
	for i := 0; i < 140; i++ {
		writeDoc(t, filepath.Join(documents, fmt.Sprintf("report_%03d.txt", i)), "alpha seekneedle beta")
	}
	writeDoc(t, filepath.Join(root, "elsewhere", ".git", "HEAD"), "ref: refs/heads/main")
	writeDoc(t, filepath.Join(root, "elsewhere", "unselected.txt"), "outsidecontent seekneedle")
	writeDoc(t, filepath.Join(documents, "node_modules", "blocked.txt"), "privatecontent seekneedle")
	writeDoc(t, filepath.Join(documents, "样本 甲.md"), "special document")
	latest := filepath.Join(documents, "report_059.txt")
	newTime := time.Now().Add(time.Hour)
	if err := os.Chtimes(latest, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	e, err := openWithService(paths, "test", model.OwnerModeDaemon, "", exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e != nil {
			_ = e.Close()
		}
	}()
	defer func() {
		if t.Failed() && e != nil {
			t.Logf("status: %+v", e.IndexStatus(""))
		}
	}()
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{documents}
	added, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
	if err != nil {
		t.Fatal(err)
	}
	id := added.Source.SourceID
	search := func(query string, scope model.SearchScope, limit int, cursor string) model.SearchBatch {
		return e.Search(context.Background(), model.SearchRequest{Scope: scope, Limit: limit, RawQuery: query, Cursor: cursor})
	}
	var first model.SearchBatch
	eventually(t, "filename search", func() bool {
		first = search("report_ ext:txt", model.ScopeFiles, 23, "")
		return len(first.Items) == 23
	})
	diag := e.DiagnosticsSummary(false)
	if len(diag.Processes) != 2 || diag.Processes[0].Role != "deziromenud" || diag.Processes[1].Role != "seekfs.walk" || diag.Processes[1].WorkingSetBytes == 0 || diag.Processes[1].PrivateBytes == 0 || diag.Processes[1].PID == os.Getpid() {
		t.Fatalf("missing actual seekfs memory: %+v", diag.Processes)
	}
	home := e.Search(context.Background(), model.SearchRequest{
		Scope: model.ScopeFiles, Limit: 12, Sort: model.SortModifiedDesc,
		Query: model.QueryAST{Filters: model.QueryFilters{InPaths: []string{documents}, Kinds: []model.EntryKindFilter{model.EntryKindFile}}},
	})
	if len(home.Items) != 12 || !strings.EqualFold(home.Items[0].NativePath, latest) {
		t.Errorf("recently modified order incorrect, count=%d coverage=%+v error=%v", len(home.Items), home.Coverage, home.Error)
	}
	seen := map[string]bool{}
	for b := first; ; b = search("report_ ext:txt", model.ScopeFiles, 23, b.NextCursor) {
		if b.Error != nil {
			t.Fatalf("pagination: %v", b.Error)
		}
		for _, it := range b.Items {
			if seen[it.NativePath] {
				t.Fatalf("duplicate result %s", it.NativePath)
			}
			seen[it.NativePath] = true
		}
		if b.NextCursor == "" {
			break
		}
	}
	if len(seen) != 140 {
		t.Fatalf("%d reports returned, first coverage=%+v", len(seen), first.Coverage)
	}
	for _, q := range []string{"report_ kind:file", "report_ size:>1", "\"样本 甲\"", "report_000 OR unselected"} {
		b := search(q, model.ScopeFiles, 5, "")
		if len(b.Items) == 0 {
			t.Errorf("%s: %+v", q, b)
		}
	}
	if b := search("report_ ext:md", model.ScopeFiles, 5, ""); len(b.Items) != 0 {
		t.Errorf("extensions: %+v", b)
	}
	eventually(t, "content search", func() bool { return len(search("seekneedle", model.ScopeContent, 5, "").Items) == 5 })
	t.Run("revalidate real filename and content for delegated searches", func(t *testing.T) {
		protected := capfs.PrivatePaths(paths)
		scope, err := capfs.Capture(documents, protected)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			scope model.SearchScope
			q     string
		}{{model.ScopeFiles, "report_059"}, {model.ScopeContent, "seekneedle"}} {
			page, err := scope.Search(t.Context(), projectSearch{e}, protected, tc.q, tc.scope, 5, "")
			if err != nil || len(page.Items) == 0 {
				t.Errorf("%s projection returned no matches: %+v err=%v", tc.scope, page, err)
			}
			for _, it := range page.Items {
				if !strings.HasPrefix(it.Name, "report_") || tc.scope == model.ScopeContent && !strings.Contains(it.Snippet, "seekneedle") {
					t.Errorf("unexpected projection: %+v", it)
				}
			}
		}
	})
	for _, q := range []string{"outsidecontent", "privatecontent"} {
		if b := search(q, model.ScopeContent, 1, ""); len(b.Items) != 0 {
			t.Errorf("scope leak: %+v", b.Items)
		}
	}
	e.mu.RLock()
	walk := e.walkEndpoint
	e.mu.RUnlock()
	beforeTrim, err := walk.info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{TrimWorkingSet: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "private walk and content service trims its own working set", func() bool {
		after, err := walk.info(t.Context())
		return err == nil && after.MenuTrimCount > beforeTrim.MenuTrimCount
	})
	if b := search("seekneedle", model.ScopeContent, 5, ""); len(b.Items) != 5 {
		t.Fatal("content no longer searchable after trim")
	}
	db := seekDB(e.dir, root)
	stat, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		writeDoc(t, filepath.Join(paths.ConfigDir, fmt.Sprintf("protected_%d", i)), "private")
	}
	time.Sleep(2800 * time.Millisecond)
	if after, err := os.Stat(db); err != nil || !after.ModTime().Equal(stat.ModTime()) {
		t.Fatalf("index refreshed itself: %v", err)
	}
	writeDoc(t, filepath.Join(documents, "newfilewatch.txt"), "freshcontent")
	eventually(t, "watcher notices new file", func() bool { return len(search("newfilewatch", model.ScopeFiles, 1, "").Items) == 1 })
	ctx, done := context.WithCancel(context.Background())
	done()
	if got := e.Search(ctx, model.SearchRequest{RawQuery: "report", Scope: model.ScopeFiles}); got.Completion != model.CompletionCancelled {
		t.Errorf("cancellation: %+v", got)
	}
	e.PauseIndex(id)
	if len(search("report", model.ScopeFiles, 10, "").Items) != 0 {
		t.Fatal("paused root still searchable")
	}
	if b := search("report_ ext:txt", model.ScopeFiles, 23, first.NextCursor); b.Error == nil || b.Error.Code != model.ErrCursorExpired {
		t.Errorf("old cursor accepted after pause: %+v", b)
	}
	e.ResumeIndex(id)
	eventually(t, "resumed", func() bool { return len(search("newfilewatch", model.ScopeFiles, 1, "").Items) == 1 })
	if _, err = e.ClearContent(id); err != nil {
		t.Fatal(err)
	}
	if b := search("seekneedle", model.ScopeContent, 1, ""); len(b.Items) != 0 || b.Error == nil || b.Error.Code != model.ErrContentNotConfigured {
		t.Fatal("content still enabled")
	}
	eventually(t, "sidecar cleared, names retained", func() bool {
		_, err := os.Stat(strings.TrimSuffix(db, ".gsi") + ".gsx")
		return os.IsNotExist(err) && len(search("newfilewatch", model.ScopeFiles, 1, "").Items) == 1
	})
	if _, err = e.ConfigureContent(protocol.ContentConfigureParams{SourceID: id, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "content is searchable after re-enable", func() bool {
		return len(search("seekneedle", model.ScopeContent, 1, "").Items) == 1
	})
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(documents, "newfilewatch.txt")); err != nil {
		t.Fatal(err)
	}
	writeDoc(t, filepath.Join(documents, "addedoffline.txt"), "offlinecontent")
	e, err = openWithService(paths, "restart", model.OwnerModeDaemon, "", exe)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "discover offline addition and deletion", func() bool {
		return len(search("addedoffline", model.ScopeFiles, 1, "").Items) == 1 &&
			len(search("newfilewatch", model.ScopeFiles, 1, "").Items) == 0
	})
	eventually(t, "offline content search", func() bool {
		return len(search("offlinecontent", model.ScopeContent, 1, "").Items) == 1
	})
	e.mu.RLock()
	stopped := e.walkEndpoint
	e.mu.RUnlock()
	beforePause, err := stopped.info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Exercise a health poll while the bridge has not yet parked.
	// A periodic refresh must leave a paused process alone.
	if _, err := stopped.call(t.Context(), request{Command: "info", MenuStandby: true}); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.notifyLocked()
	e.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	if r, err := stopped.info(t.Context()); err != nil || !r.MenuStandby {
		t.Fatalf("health poll resumed standby: %v", err)
	}
	// Even a stale GUI's unload flag must not tear down a warm worker.
	if result, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, UnloadIndexes: true, ReleaseWorkers: true}); err != nil || result.WorkingSetTrimmed {
		t.Fatalf("pause-only: %+v %v", result, err)
	}
	eventually(t, "hidden worker paused", func() bool {
		r, err := stopped.info(t.Context())
		return err == nil && r.MenuStandby
	})
	time.Sleep(1300 * time.Millisecond)
	if r, err := stopped.info(t.Context()); err != nil || !r.MenuStandby || r.MenuTrimCount != beforePause.MenuTrimCount {
		t.Fatalf("unchecked cleanup fired: %v %+v", err, r)
	}
	if _, err := e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true, TrimWorkingSet: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "trim while paused without restarting", func() bool {
		r, err := stopped.info(t.Context())
		return err == nil && r.MenuStandby && r.MenuTrimCount > beforePause.MenuTrimCount
	})
	paused, err := stopped.info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true, TrimWorkingSet: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second hide reclaims same sleeping worker", func() bool {
		r, err := stopped.info(t.Context())
		return err == nil && r.PID == paused.PID && r.MenuStandby && r.MenuTrimCount > paused.MenuTrimCount
	})
	// A notification arriving while paused must survive until the next
	// search. The watcher must not process it or discard its handle early.
	idleDB, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	writeDoc(t, filepath.Join(documents, "warmresumefile.txt"), "warmresumemarker")
	time.Sleep(1200 * time.Millisecond)
	if now, err := os.Stat(db); err != nil || !idleDB.ModTime().Equal(now.ModTime()) {
		t.Fatal("walk refreshed during standby")
	}
	_ = e.DiagnosticsSummary(false)
	_ = e.ListSources()
	e.Search(t.Context(), model.SearchRequest{Scope: model.ScopeFiles})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e.Search(ctx, model.SearchRequest{RawQuery: "stale", Scope: model.ScopeContent})
	e.mu.RLock()
	asleep := e.parked
	e.mu.RUnlock()
	if !asleep {
		t.Fatal("status request woke sleeping index")
	}
	if b := search("report_001", model.ScopeFiles, 1, ""); len(b.Items) != 1 {
		t.Fatalf("first filename query after idle: %+v", b)
	}
	eventually(t, "content after idle", func() bool { return len(search("seekneedle", model.ScopeContent, 1, "").Items) == 1 })
	eventually(t, "catch up on changes during standby", func() bool {
		return len(search("warmresumefile", model.ScopeFiles, 1, "").Items) == 1 && len(search("warmresumemarker", model.ScopeContent, 1, "").Items) == 1
	})
	if r, err := stopped.info(t.Context()); err != nil || r.PID != stopped.pid || r.MenuStandby {
		t.Fatalf("search failed to reuse warm worker: %v", err)
	}
	if _, err = e.TrimMemoryWithParams(t.Context(), protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true, TrimWorkingSet: true, ReleaseWorkers: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "explicit unload after idle", func() bool {
		e.mu.RLock()
		defer e.mu.RUnlock()
		return e.parked && e.walkEndpoint.pid == 0
	})
	if b := search("report_001", model.ScopeFiles, 1, ""); len(b.Items) != 1 {
		t.Fatalf("failed to reload disk index: %+v", b)
	}
	e.mu.RLock()
	reloaded := e.walkEndpoint.pid
	e.mu.RUnlock()
	if reloaded == 0 || reloaded == stopped.pid {
		t.Fatal("idle worker was not replaced")
	}
	if _, err = e.RemoveSource(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "private db removed", func() bool { _, err := os.Stat(db); return os.IsNotExist(err) })
	if len(search("report", model.ScopeFiles, 1, "").Items) > 0 {
		t.Fatal("removed location searchable")
	}
}

func TestLegacySettingsMigration(t *testing.T) {
	p := tempPaths(t, t.TempDir())
	legacy := configuration{Sources: []model.Source{{SourceID: "old", Mode: model.SourceModeNTFSAccelerated, NativeRoot: filepath.VolumeName(p.EngineStateDir) + "\\", ContentPolicy: model.ContentPolicy{Enabled: true}}}}
	data, _ := json.Marshal(struct {
		configuration
		Runtimes map[string]map[string]bool `json:"source_runtimes"`
	}{legacy, map[string]map[string]bool{"old": {"paused": true}}})
	path := filepath.Join(p.EngineStateDir, "engine_state.json")
	writeDoc(t, path, string(data))
	e, err := openWithService(p, "test", model.OwnerModeDaemon, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s := e.ListSources().Sources[0]
	if e.IndexStatus(s.SourceID).Statuses[0].State != model.SourceStatePaused {
		t.Fatal("migration resumed a paused volume")
	}
	if s.ContentPolicy.Enabled || !s.PendingRepair || s.Mode != model.SourceModeNTFSAccelerated {
		t.Fatalf("migration: %+v", s)
	}
	if old, _ := os.ReadFile(path); string(old) != string(data) {
		t.Fatal("overwrote legacy index state")
	}
	if _, err = e.ConfigureContent(protocol.ContentConfigureParams{SourceID: s.SourceID, ContentPolicy: &model.ContentPolicy{Enabled: true}}); err == nil {
		t.Fatal("drive-wide document extraction allowed")
	}
}
func TestOnlyDriveLettersCanBeSentToSupervisor(t *testing.T) {
	for _, v := range []string{"x:", "Z:/", "X:;C:", "C:\\docs", "\\\\host\\path", "A:&& echo x", "0:"} {
		if validVolume(v) {
			t.Errorf("accepted %q", v)
		}
	}
	for _, v := range []string{"A:", "C:", "Z:"} {
		if !validVolume(v) {
			t.Errorf("rejected %q", v)
		}
	}
	if validPipe("\\\\server\\pipe\\external") {
		t.Fatal("non-local named pipe accepted")
	}
	if got := compactRoots([]string{"C:\\foo", "C:\\foo\\bar", "c:\\FOO", "C:\\foobar"}); !slices.Equal(got, []string{"C:\\foo", "C:\\foobar"}) {
		t.Errorf("roots: %+v", got)
	}
}
func TestCancelBlockedServiceCall(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx, done := context.WithCancel(context.Background())
	defer done()
	go func() { var r request; _ = json.NewDecoder(b).Decode(&r); done() }()
	stopped := make(chan error, 1)
	go func() { stopped <- exchangeJSON(ctx, a, request{Command: "search"}, &response{}) }()
	select {
	case err := <-stopped:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked seekfs call ignored cancellation")
	}
}

// Use the same initially empty service as the privileged launcher, without
// elevating or enabling a drive. The control protocol has no file operations.
func checkPrivateService(t *testing.T, exe string) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	t.Setenv("SEEKFS_CONTENT_SEARCH", "1")
	t.Setenv("SEEKFS_CONTENT_SCOPE", "auto")
	image, err := stageSessionImage(exe, dir)
	if err != nil {
		t.Fatal(err)
	}
	session := &volumeSession{ctx: ctx, opts: serviceOptions{exe: image, dir: dir}}
	call := func(action string) (sessionReply, bool) {
		a, b := net.Pipe()
		defer a.Close()
		done := make(chan bool, 1)
		go func() { done <- serveControl(a, session) }()
		var r sessionReply
		err := exchangeJSON(ctx, b, sessionRequest{Action: action}, &r)
		b.Close()
		if err != nil {
			t.Fatal(err)
		}
		return r, <-done
	}
	defer session.stop()
	if r, stop := call("status"); stop || r.Error != "" || !r.Parked || r.PID != 0 || session.p != nil || r.ControllerVersion != model.AppVersion {
		t.Fatal("cold controller launched an unnecessary worker")
	}
	if r, stop := call("sync"); stop || r.Error != "" || r.Parked || r.PID <= 0 {
		t.Fatalf("first sync: %+v", r)
	}
	p := session.p
	eventually(t, "empty service is ready", func() bool {
		i, err := p.info(ctx)
		return err == nil && !i.Loading && len(i.DBs) == 0 && (i.Content == nil || i.Content.Docs == 0)
	})
	state, err := p.call(ctx, request{Command: "settings-get"})
	if err != nil {
		t.Fatal(err)
	}
	if c := state.Settings.Content; c.Enabled || c.Git || c.Mode != "off" {
		t.Fatalf("private service enabled content discovery: %+v", c)
	}
	for _, v := range state.Settings.Volumes {
		if v.Indexed {
			t.Fatalf("unexpected startup volume %v", v)
		}
	}
	if r, stop := call("status"); stop || r.Error != "" || r.PID != p.pid || r.Pipe != p.pipe {
		t.Fatal("bad status reply")
	}
	if r, stop := call("sync"); stop || r.Error != "" || r.PID != p.pid || r.Pipe != p.pipe {
		t.Fatal("unchanged session recycled seekfs")
	}
	if r, stop := call("search"); stop || r.Error == "" {
		t.Fatal("unexpected elevated search")
	}
	checkStandbyWhilePeerRetries(t, p)
	if r, stop := call("park"); stop || r.Error != "" || !r.Parked || r.PID != 0 {
		t.Fatalf("park: %+v", r)
	}
	select {
	case <-p.done:
	default:
		t.Fatal("park left a seekfs worker running")
	}
	if r, stop := call("status"); stop || !r.Parked || session.p != nil {
		t.Fatal("status woke dormant service")
	}
	if r, stop := call("resume"); stop || r.Error != "" || r.Parked || r.PID <= 0 {
		t.Fatalf("resume: %+v", r)
	}
	p = session.p
	if r, stop := call("stop"); !stop || r.Error != "" {
		t.Fatal("stop failed")
	}
	select {
	case <-p.done:
	default:
		t.Fatal("seekfs still running")
	}
}

func checkNameCacheRestart(t *testing.T, exe string) {
	root := t.TempDir()
	paths := tempPaths(t, t.TempDir())
	old := filepath.Join(root, "sub", "oldname.txt")
	writeDoc(t, old, "old version")
	open := func() *Engine {
		e, err := openWithService(paths, "restart", model.OwnerModeDaemon, "", exe)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	defer func() { _ = e.Close() }()
	if _, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	found := func(s string) bool {
		return len(e.Search(t.Context(), model.SearchRequest{RawQuery: s, Scope: model.ScopeFiles, Limit: 5}).Items) > 0
	}
	eventually(t, "created initial names", func() bool { return found("oldname") })
	_ = e.Close()
	db := seekDB(e.dir, root)
	before, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	e = open()
	eventually(t, "cached names with counts", func() bool {
		st := e.IndexStatus("").Statuses[0]
		return st.State == model.SourceStateReady && st.Counts.Indexed > 0 && found("oldname")
	})
	time.Sleep(1400 * time.Millisecond)
	_ = e.Close()
	if after, err := os.Stat(db); err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged tree rewritten on startup")
	}
	if err := os.Rename(old, filepath.Join(root, "sub", "newname.txt")); err != nil {
		t.Fatal(err)
	}
	e = open()
	eventually(t, "names-only after offline rename", func() bool { return found("newname") && !found("oldname") })
}

func checkCacheRecovery(t *testing.T, exe string) {
	paths := tempPaths(t, t.TempDir())
	healthy, damaged := t.TempDir(), t.TempDir()
	writeDoc(t, filepath.Join(healthy, "recovered_1.txt"), "good")
	writeDoc(t, filepath.Join(damaged, "recovered_2.txt"), "damaged")
	open := func() *Engine {
		e, err := openWithService(paths, "recovery", model.OwnerModeDaemon, "", exe)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	defer func() { _ = e.Close() }()
	for _, dir := range []string{healthy, damaged} {
		if _, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: dir, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
			t.Fatal(err)
		}
	}
	found := func() bool {
		return len(e.Search(t.Context(), model.SearchRequest{RawQuery: "recovered_", Scope: model.ScopeFiles, Limit: 5}).Items) == 2
	}
	eventually(t, "both databases loaded", found)
	_ = e.Close()
	before, err := os.Stat(seekDB(e.dir, healthy))
	if err != nil {
		t.Fatal(err)
	}
	writeDoc(t, seekDB(e.dir, damaged), "truncated file")
	e = open()
	eventually(t, "repair a single bad database", found)
	_ = e.Close()
	if after, err := os.Stat(seekDB(e.dir, healthy)); err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("healthy database rebuilt during recovery")
	}
}

func TestStartupElevationPolicy(t *testing.T) {
	declined := errors.New("UAC declined")
	for _, tt := range []struct {
		name           string
		alreadyRunning bool
		elevateErr     error
		wantRequests   int
	}{
		{"live or loading session", true, nil, 0},
		{"missing", false, nil, 1},
		{"declined", false, declined, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			attempts := 0
			err := ensureSession(func(ctx context.Context) bool {
				if ctx.Err() != nil {
					t.Fatalf("expired probe context: %v", ctx.Err())
				}
				return tt.alreadyRunning || attempts > 0 && tt.elevateErr == nil
			}, func() error { attempts++; return tt.elevateErr })
			if attempts != tt.wantRequests || !errors.Is(err, tt.elevateErr) {
				t.Fatalf("attempts=%d, err=%v", attempts, err)
			}
		})
	}
}

func TestPrivateVolumesAreValidatedAndDeduplicated(t *testing.T) {
	o := serviceOptions{dir: t.TempDir()}
	fixed := func(v string) bool { return v == "C:" || v == "F:" }
	for _, req := range []sessionRequest{
		{Volumes: []string{"F:/path"}}, {Volumes: []string{"f:"}}, {Volumes: []string{"X:"}}, {Volumes: []string{"C:"}, Rebuild: []string{"F:"}},
	} {
		if _, err := volumeOptions(o, req, fixed); err == nil {
			t.Fatalf("invalid request: %v", req)
		}
	}
	a, err := volumeOptions(o, sessionRequest{Volumes: []string{"F:", "C:", "C:"}, Rebuild: []string{"F:", "F:"}}, fixed)
	if err != nil || !slices.Equal(a.volumes, []string{"C:", "F:"}) || !slices.Equal(a.rebuild, []string{"F:"}) || !slices.Equal(a.dbs, []string{filepath.Join(o.dir, "indexes", "seekfs_c.gsi"), filepath.Join(o.dir, "indexes", "seekfs_f.gsi")}) {
		t.Fatal(a, err)
	}
	paused, err := volumeOptions(a, sessionRequest{}, fixed)
	if err != nil || len(paused.dbs) != 0 || len(paused.rebuild) != 0 || len(paused.volumes) != 0 {
		t.Fatal("paused volume would reactivate")
	}
	b, err := volumeOptions(paused, sessionRequest{Volumes: []string{"C:", "F:"}}, fixed)
	if err != nil || len(b.rebuild) != 0 || !slices.Equal(a.dbs, b.dbs) {
		t.Fatal("resume does not reuse DB")
	}
}

func checkSeparatePolicies(t *testing.T, exe string) {
	root := t.TempDir()
	plain, web := filepath.Join(root, "plain"), filepath.Join(root, "web")
	writeDoc(t, filepath.Join(plain, "story.txt"), "ordinarydoc")
	writeDoc(t, filepath.Join(plain, "page.html"), "<html><body>blockedhtml</body></html>")
	writeDoc(t, filepath.Join(web, "story.txt"), "blockedplain")
	writeDoc(t, filepath.Join(web, "page.html"), "<html><body>ordinaryhtml</body></html>")
	writeDoc(t, filepath.Join(web, "private.html"), "<html><body>restrictedword</body></html>")
	paths := tempPaths(t, t.TempDir())
	e, err := openWithService(paths, "test", model.OwnerModeDaemon, "", exe)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	add := func(dir, group string, skip ...string) model.Source {
		t.Helper()
		cp := model.DefaultContentPolicy()
		cp.Enabled = true
		cp.FormatGroups = []string{group}
		cp.ExcludeGlobs = skip
		a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: dir, Mode: model.SourceModeDirectoryWalk, ContentPolicy: cp})
		if err != nil {
			t.Fatal(err)
		}
		return a.Source
	}
	first := add(plain, "text", "**/private.html")
	second := add(web, "html", "**/private.html")
	search := func(q string) int {
		return len(e.Search(t.Context(), model.SearchRequest{Scope: model.ScopeContent, Limit: 5, RawQuery: q}).Items)
	}
	eventually(t, "simultaneous text and HTML", func() bool { return search("ordinarydoc") == 1 && search("ordinaryhtml") == 1 })
	e.mu.RLock()
	ep := e.routes[0].ep
	e.mu.RUnlock()
	for _, q := range []string{"blockedplain", "blockedhtml", "restrictedword"} {
		raw, err := ep.call(t.Context(), request{Command: "search", Query: "content:" + q, Limit: 5})
		if err != nil || !raw.OK || len(raw.Rows)+len(raw.Results) > 0 {
			t.Errorf("unexpected raw service hit for %q: %v, rows %v, message %s", q, err, raw.Rows, raw.Message)
		}
		if search(q) != 0 {
			t.Errorf("format or exclusion crossed a folder boundary: %s", q)
		}
	}
	if b := e.Search(t.Context(), model.SearchRequest{Scope: model.ScopeFiles, Limit: 5, RawQuery: "story"}); len(b.Items) != 0 {
		t.Error("content-only results disclosed as filenames")
	}
	// The untouched source still excludes private.html. Its rule must not
	// suppress a file with that name below the second source.
	cp := second.ContentPolicy
	cp.ExcludeGlobs = nil
	if _, err := e.ConfigureContent(protocol.ContentConfigureParams{SourceID: second.SourceID, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "per-source exclusion removed", func() bool { return search("restrictedword") == 1 })
	cp = first.ContentPolicy
	cp.FormatGroups = []string{"html"}
	if _, err := e.ConfigureContent(protocol.ContentConfigureParams{SourceID: first.SourceID, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "changed policy", func() bool {
		return search("blockedhtml") == 1 && search("ordinarydoc") == 0 && search("ordinaryhtml") == 1
	})
	_ = e.Close()
	e, err = openWithService(paths, "lazy", model.OwnerModeDaemon, "", exe)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	eventually(t, "content-only databases stay closed on restart", func() bool {
		st := e.IndexStatus("").Statuses
		return len(st) == 2 && st[0].ContentDormant && st[1].ContentDormant
	})
	e.Search(t.Context(), model.SearchRequest{RawQuery: "story", Scope: model.ScopeFiles, Limit: 1})
	e.mu.RLock()
	sleeping := e.contentSleeping && e.walkEndpoint.pid == 0
	e.mu.RUnlock()
	if !sleeping {
		t.Fatal("filename search reopened document databases")
	}
	if search("ordinaryhtml") != 1 {
		t.Fatal("first content search did not resume cached database")
	}
}

func TestContentDeltaHealth(t *testing.T) {
	for _, ch := range []contentStatus{{State: "degraded", ScopeReconcile: true, Docs: 139760}, {State: "degraded", ExtractorRefresh: true}} {
		if !ch.servingDelta() {
			t.Fatal("searchable delta mislabeled as index failure")
		}
		for _, fail := range []func(*contentStatus){
			func(c *contentStatus) { c.Incomplete = true }, func(c *contentStatus) { c.Partial = true },
			func(c *contentStatus) { c.BuildError = "disk full" }, func(c *contentStatus) { c.State = "stale" },
			func(c *contentStatus) { c.SidecarBytes = 2; c.SidecarCap = 1 },
			func(c *contentStatus) { c.ScopeReconcile = false; c.ExtractorRefresh = false },
		} {
			bad := ch
			fail(&bad)
			if bad.servingDelta() {
				t.Fatalf("masked content failure %+v", bad)
			}
		}
	}
}

func TestIndependentContentFailure(t *testing.T) {
	var st model.IndexStatus
	ready(&st, 5846627)
	reportContentError(&st, true, "disk full")
	if st.State != model.SourceStateReady || st.Counts.Indexed != 5846627 || !st.Coverage.Complete || st.ContentError != "disk full" || st.Reason != "" {
		t.Fatalf("content overwrote file status: %+v", st)
	}
	var content model.IndexStatus
	reportContentError(&content, false, "unavailable")
	if !content.Coverage.Partial || content.State != model.SourceStateDegraded {
		t.Fatal("hidden content-only failure")
	}
}

func TestContentJoinsFilenameResume(t *testing.T) {
	wait := make(chan struct{})
	e := &Engine{walk: &serviceProcess{}, resuming: wait, wake: make(chan struct{}, 1)}
	// A filename-only reconcile is still in flight when a content query
	// clears contentSleeping. The warm worker alone cannot serve this query.
	e.finishResumeLocked(true)
	select {
	case <-wait:
		t.Fatal("released content search before restoring its route")
	default:
	}
	select {
	case <-e.wake:
	default:
		t.Fatal("no follow-up reconcile")
	}
	e.finishResumeLocked(false)
	select {
	case <-wait:
	default:
		t.Fatal("search still waiting after full resume")
	}
}

func TestParkControllerCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name              string
		ep                endpoint
		parkErr, syncErr  error
		wantSync, wantErr bool
	}{
		{"modern", endpoint{controller: 1}, nil, nil, false, false},
		{"legacy", endpoint{}, errUnsupportedControl, nil, true, false},
		{"failed legacy sync", endpoint{}, errUnsupportedControl, context.DeadlineExceeded, true, true},
		{"timeout", endpoint{}, context.DeadlineExceeded, nil, false, true},
		{"ignored", endpoint{controller: 1, pid: 2}, nil, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			ep, err := parkController(t.Context(), func(ctx context.Context, req sessionRequest) (endpoint, error) {
				calls = append(calls, req.Action)
				if len(req.Rebuild)+len(req.Volumes) != 0 {
					t.Fatal("unexpected volume selection")
				}
				if req.Action == "park" {
					return tc.ep, tc.parkErr
				}
				return endpoint{controller: 1, pid: 3}, tc.syncErr
			})
			want := []string{"park"}
			if tc.wantSync {
				want = append(want, "sync")
			}
			if err == nil && tc.wantSync && ep.pid != 3 {
				t.Fatal("lost legacy worker in diagnostics")
			}
			if !slices.Equal(calls, want) || (err != nil) != tc.wantErr {
				t.Fatalf("calls=%v err=%v", calls, err)
			}
		})
	}
}

func TestUpgradeRetiresOnlyProbedSession(t *testing.T) {
	for _, tc := range []struct {
		name, version                   string
		installing, missing, busy, stop bool
	}{
		{"no control pipe", "", true, true, false, false},
		{"old controller without version", "", false, false, false, true},
		{"outdated controller", "0.1.8", false, false, false, true},
		{"ordinary restart", model.AppVersion, false, false, false, false},
		{"in-place reinstall", model.AppVersion, true, false, false, true},
		{"busy controller", "", true, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			stops, probes := 0, 0
			err := retireController(ctx, tc.installing, func(ctx context.Context, pid int, r sessionRequest) (sessionReply, error) {
				switch r.Action {
				case "status":
					probes++
					if tc.missing {
						return sessionReply{}, windows.ERROR_FILE_NOT_FOUND
					}
					if tc.busy {
						return sessionReply{}, context.DeadlineExceeded
					}
					if probes > 1 {
						return sessionReply{ControllerPID: 456}, nil
					}
					return sessionReply{ControllerPID: 123, ControllerVersion: tc.version, Parked: true}, nil
				case "stop":
					if pid != 123 {
						t.Fatalf("unexpected controller PID: %d", pid)
					}
					stops++
					return sessionReply{ControllerPID: 123, Parked: true}, nil
				default:
					t.Fatalf("unexpected operation %q", r.Action)
				}
				return sessionReply{}, nil
			})
			if (err != nil) != tc.busy || (stops == 1) != tc.stop || stops > 1 || tc.stop && probes != 2 {
				t.Fatalf("stops=%d probes=%d err=%v", stops, probes, err)
			}
		})
	}
}

type projectSearch struct{ engine *Engine }

func (c projectSearch) Search(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
	b := c.engine.Search(ctx, p.ToSearchRequest("projected"))
	return &b, nil
}

func TestPublishedVolumeRecovery(t *testing.T) {
	src := model.Source{SourceID: "c", Mode: model.SourceModeNTFSAccelerated, NamePolicy: model.NamePolicy{Enabled: true}}
	for _, tc := range []struct {
		state   string
		want    model.SourceState
		scanned int64
	}{
		{"replaying", model.SourceStateCatchingUp, 5316365},
		{"rebuilding", model.SourceStateRebuilding, 1388},
		{"stale", model.SourceStateDegraded, 0},
	} {
		st := initialStatus(src, false)
		v := volumeState{State: tc.state, Entries: 5316365, Indexed: true, Error: "real failure"}
		if !updatePublishedVolume(&st, v, 1388) || st.State != tc.want || st.Counts.Scanned != tc.scanned || st.Counts.Indexed != 5316365 || st.Coverage.Complete {
			t.Fatalf("wrong %s status %+v", tc.state, st)
		}
		e := &Engine{cfg: configuration{Sources: []model.Source{src}}, status: map[string]model.IndexStatus{"c": st}}
		if tc.state == "stale" {
			if st.Reason != v.Error || !st.Coverage.Partial || st.Coverage.Building || !e.canParkLocked() {
				t.Fatalf("failed repair %+v", st)
			}
		} else if st.Reason != "" || st.ErrorCode != "" || !st.Coverage.Building || e.canParkLocked() {
			t.Fatalf("cannot park active repair %+v", st)
		}
	}
	for _, v := range []volumeState{{State: "ready", Indexed: true, Entries: 13}, {State: "error", Indexed: true, Entries: 13}, {State: "stale", Indexed: true}, {State: "stale", Entries: 22}} {
		st := initialStatus(src, false)
		if updatePublishedVolume(&st, v, 0) {
			t.Fatal("not a published volume in recovery", v)
		}
	}
}

func checkFilenameRanking(t *testing.T, exe string) {
	root := t.TempDir()
	e, err := openWithService(tempPaths(t, t.TempDir()), "test", model.OwnerModeDaemon, "", exe)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	searchcheck.Seed(t, root)
	if _, err = e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "ranked search", func() bool {
		b := e.Search(t.Context(), model.SearchRequest{Scope: model.ScopeFiles, Limit: 23, RawQuery: "documents"})
		return len(b.Items) == 23 && !b.Coverage.Building
	})
	searchcheck.Verify(t, root, e.Search)
}

func TestMissingContentStatusCannotBlockStandbyForever(t *testing.T) {
	var e Engine
	info := response{OK: true}
	if e.contentUnavailable(info) || e.contentUnavailable(info) || !e.contentUnavailable(info) {
		t.Fatal("missing grace period or unlimited wait")
	}
	for _, busy := range []response{{OK: true, Loading: true}, {OK: true, MenuBusy: true}, {OK: true, Content: &contentStatus{State: "ready"}}} {
		if e.contentUnavailable(busy) || e.contentUnavailable(info) {
			t.Fatal("grace period lost after recovery")
		}
	}
}
