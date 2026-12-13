//go:build ignore

// Build the real Windows seekfs service from a pinned upstream Go module.
// Upstream declares "module seekfs" and exposes the engine as a main package.
// Build it in its own module, without changing our go.mod or the module cache.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	version  = "v1.12.1"
	revision = "05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef"
	sum      = "h1:0RsQPZAAfdv2931OaEoauSSxvEJAM1m0MYL1K15R5gI="
	modSum   = "h1:Q/o5+G0RhU7edqVQBnDUo7DYg5RERtg1PHzmMB887xw="
)

//go:embed seekfs_walk.go.in
var walkIntegration []byte

//go:embed seekfs_content.go.in
var contentIntegration []byte

//go:embed seekfs_memory.go.in
var memoryIntegration []byte

//go:embed seekfs_volumes.go.in
var volumeIntegration []byte

//go:embed seekfs_service_test.go.in
var serviceTest []byte

//go:embed gen_winres.go
var resourceTool []byte

// Build a private copy. The module cache stays read-only. Every hook must
// match exactly once, so an upstream change cannot silently drop a guard.
func prepareSource(dest, source string) error {
	if err := os.CopyFS(dest, os.DirFS(source)); err != nil {
		return err
	}
	dir := filepath.Join(dest, "cmd", "seekfs")
	// Upstream's single rsrc.syso has an icon only and targets x64. Regenerate
	// for the selected architecture with the same seekfs icon and version info.
	if err := os.Remove(filepath.Join(dir, "rsrc.syso")); err != nil {
		return err
	}
	for name, hook := range map[string][]byte{
		"deziromenu_content.go":      contentIntegration,
		"deziromenu_walk.go":         walkIntegration,
		"deziromenu_memory.go":       memoryIntegration,
		"deziromenu_volumes.go":      volumeIntegration,
		"deziromenu_service_test.go": serviceTest,
	} {
		compiled, err := format.Source(hook)
		if err != nil {
			return fmt.Errorf("compile %s: %w", name, err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), compiled, 0600); err != nil {
			return err
		}
	}
	for file, edits := range map[string][][2]string{
		"content_scope_allows.go": {
			{"ext := contentPathExtension(p)", "ext := contentPathExtension(p)\n if !menuContentAllowed(p,ext){return \"\",\"\",\"exclude\",false}"},
		},
		"content_scope_scan.go": {
			{"if reason, skip := contentInclusionSkip(p, base, ext, size, dec.repo", "if !menuContentAllowed(p,ext){ w.reject(\"exclude\",size);return out,false }\n if reason, skip := contentInclusionSkip(p, base, ext, size, dec.repo"},
		},
		"content_scope_identity.go": {
			{"return sha256.Sum256(b)", "if menuPrivate {b=append(b,menuProfileJSON...)}\n return sha256.Sum256(b)"},
		},
		"content_service_build.go": {
			{"contentFileExtractContext(ctx, item.inRepo)", "menuFileContext(ctx, item.inRepo,item.path)"},
		},
		"content_service.go": {
			{"contentFileExtractContext(ctx, inRepo)", "menuFileContext(ctx, inRepo,path)"},
		},
		"content_filter.go": {
			{"contentFileExtractContext(ctx, inRepo)", "menuFileContext(ctx, inRepo,path)"},
		},
		"index_format.go": {
			{"encodeUint32Section(nameOrder)", "menuRankSection(nameOrder,nameRank)"},
			{"indexSectionSRNK, encodeUint32Section(order)", "indexSectionSRNK, menuRankSection(order,rank)"},
			{"indexSectionMRNK, encodeUint32Section(order)", "indexSectionMRNK, menuRankSection(order,rank)"},
			{"indexSectionERNK, encodeUint32Section(order)", "indexSectionERNK, menuRankSection(order,rank)"},
			{"indexSectionTRNK, encodeUint32Section(order)", "indexSectionTRNK, menuRankSection(order,rank)"},
			{"indexSectionPRNK, encodeUint32Section(order)", "indexSectionPRNK, menuRankSection(order,rank)"},
			{"emitSubtree := func(parts ...[]uint32) error {", "emitSubtree := func(parts ...[]uint32) error {\n if menuPrivate && len(vol.subtreeStart)>0 {parts=append([][]uint32{vol.subtreeStart},parts...)}"},
		},
		"service_state.go": {
			{"if idle > 0 {\n\t\t\tgo serviceIdleMemoryReleaseLoop(s, idle)", "if menuPrivate {s.menuAfterActivity()} else if idle > 0 {\n go serviceIdleMemoryReleaseLoop(s, idle)"},
			{"func (s *goSearchService) startBackgroundNameTrigramBuilds(volumes []*serviceVolumeIndex) {", "func (s *goSearchService) startBackgroundNameTrigramBuilds(volumes []*serviceVolumeIndex) {\n s.menuAfterActivity()"},
		},
		"service_protocol.go": {
			{"type serviceResponse struct {", "type serviceResponse struct {\n MenuTrimCount uint64 `json:\"menu_trim_count,omitempty\"`\n MenuScanned map[string]int64 `json:\"menu_scanned,omitempty\"`"},
			{"resp.ExecutableHash = executableContentHash(exe)", "if menuPrivate {resp.ExecutableHash=menuImageHash();resp.MenuScanned=menuProgress();resp.MenuTrimCount=menuTrimCount.Load()}else{resp.ExecutableHash = executableContentHash(exe)}"},
			{"func serviceLog(format string, args ...any) {", "func serviceLog(format string, args ...any) {\n if menuPrivate{return}"},
		},
		"bench.go": {
			{"type serviceRequest struct {", "type serviceRequest struct {\n MenuIdle bool `json:\"menu_idle,omitempty\"`"},
		},
		"service_server.go": {
			{"func (s *goSearchService) serviceCommandInfo(w io.Writer, req *serviceRequest) {", "func (s *goSearchService) serviceCommandInfo(w io.Writer, req *serviceRequest) {\n if menuPrivate && req!=nil && req.MenuIdle {s.menuScheduleRelease(true)}"},
			{"info.Memory = vol.residentMemoryInfo()", "if !menuPrivate {info.Memory = vol.residentMemoryInfo()}"},
			{"func serviceCommandAllowed(command string, caps serviceCapabilities) bool {", "func serviceCommandAllowed(command string, caps serviceCapabilities) bool {\n if menuPrivate && classifyServiceCommand(command)!=serviceCommandReadOnly{return false}"},

			{"func (s *goSearchService) serviceCommandSearch(w io.Writer, caps serviceCapabilities, principal servicePrincipal, req *serviceRequest) {", "func (s *goSearchService) serviceCommandSearch(w io.Writer, caps serviceCapabilities, principal servicePrincipal, req *serviceRequest) {\n defer s.menuAfterActivity()"},
		},
		"mft_windows.go": {
			{"consumed += int64(n)", "consumed += int64(n)\n menuScanned(len(nodes))"},
		},
		"index_build.go": {
			{"enumData.StartFileReferenceNumber = binary.LittleEndian.Uint64(buffer[:8])", "menuScanned(len(nodes))\n enumData.StartFileReferenceNumber = binary.LittleEndian.Uint64(buffer[:8])"},
			{"buildRecordsFromMFT(idx, entries)", "menuScanned(len(entries))\n buildRecordsFromMFT(idx, entries)"},

			{"func walkRoot(root string, idx *Index) error {", `func walkRoot(root string, idx *Index) error {
                return menuWalkRoot(root, idx, nil)
            }
            func menuWalkRoot(root string, idx *Index, visit func(string,fs.FileInfo)error) error {`},
			{"name := d.Name()\n\t\tidx.Entries = append(idx.Entries, Entry{", `if visit != nil { return visit(path, info) }
            name := d.Name()
            idx.Entries = append(idx.Entries, Entry{`},
			{"return filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {", `return filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
                if err == nil && menuSkipWalkPath(path) {
                    if d.IsDir() { return filepath.SkipDir }
                    return nil
                }`},
		},
		"service_runtime.go": {
			{"indexes, volumes, total, err := loadConfiguredVolumes(s.dbs)", "indexes, volumes, total, err := s.menuLoadVolumes()"},
		},
		"service_replay.go": {
			// Use seekfs's existing service test seam for the startup builder too.
			{`return nil, errors.New("stale index rebuild requires a volume and db path")
	}
	idx, err := indexUSNVolume(vol.volume)`, `return nil, errors.New("stale index rebuild requires a volume and db path")
    }
    idx, err := serviceIndexUSNVolume(vol.volume)`},
			{`go s.watchWalkRoot(vol, root)
	}`, `go s.watchWalkRoot(vol, root)
            }
            if menuCachedWalk(vol.dbPath){go s.menuValidateCache(vol)}`},
			{"idx, err := rebuildWalkIndex(vol)", `if reason == "startup" && menuWalkUnchanged(vol.index) { return nil }
            idx, err := rebuildWalkIndex(vol)`},
			{"handle, err := openDirectoryForChanges(root)", "var nextRefresh time.Time\nhandle, err := openDirectoryForChanges(root)"},
			{`if errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
				_ = s.rebuildWalkVolumeInPlace(vol, "watch-overflow")
				continue
			}
			serviceLog("walk watcher read error root=%s db=%s err=%v", root, vol.dbPath, err)
			select {
			case <-s.stop:
				return
			case <-time.After(5 * time.Second):
				continue
			}`, `if errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
                bytesReturned = 0
            } else {
                serviceLog("walk watcher read error root=%s db=%s err=%v", root, vol.dbPath, err)
                select {
                case <-s.stop: return
                case <-time.After(5*time.Second): continue
                }
            }`},
			{"reason, debounce := walkRebuildPlan(buffer[:bytesReturned], bytesReturned == 0)", `if menuSkipWalkBatch(root,buffer[:bytesReturned]){continue}
            reason, debounce := walkRebuildPlan(buffer[:bytesReturned], bytesReturned == 0)
            debounce=menuDebounceWalk(debounce,nextRefresh)`},
			{`if err := s.rebuildWalkVolumeInPlace(vol, reason); err != nil {`, `started:=time.Now()
            if err := s.rebuildWalkVolumeInPlace(vol, reason); err != nil {`},
			{`serviceLog("walk watcher rebuild error root=%s db=%s err=%v", root, vol.dbPath, err)
		}`, `serviceLog("walk watcher rebuild error root=%s db=%s err=%v", root, vol.dbPath, err)
            }
            nextRefresh=time.Now().Add(min(10*time.Minute,max(2*time.Second,20*time.Since(started))))`},
		},
	} {
		path := filepath.Join(dir, file)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body := strings.ReplaceAll(string(src), "\r\n", "\n")
		for _, pair := range edits {
			if strings.Count(body, pair[0]) != 1 {
				return fmt.Errorf("seekfs %s: unexpected %s for %q", version, file, pair[0])
			}
			body = strings.Replace(body, pair[0], pair[1], 1)
		}
		compiled, err := format.Source([]byte(body))
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, compiled, 0600); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	arch := flag.String("arch", runtime.GOARCH, "target architecture (amd64 or arm64)")
	out := flag.String("out", "bin/seekfs.exe", "output executable")
	check := flag.Bool("check-service", false, "run the isolated synthetic NTFS service test on the Windows build host")
	flag.Parse()
	if *check && (runtime.GOOS != "windows" || *arch != runtime.GOARCH) {
		fail("-check-service requires a native Windows build")
	}
	if *arch != "amd64" && *arch != "arm64" {
		fail("unsupported Windows architecture %q", *arch)
	}
	target, err := filepath.Abs(*out)
	if err != nil {
		fail("%v", err)
	}
	cmd := exec.Command("go", "mod", "download", "-json", "github.com/holdfast-labs/seekfs@"+version)
	cmd.Stderr = os.Stderr
	raw, err := cmd.Output()
	if err != nil {
		fail("download seekfs: %v\n%s", err, raw)
	}
	var m struct {
		Dir, Sum, GoModSum string
		Origin             *struct{ Hash string }
	}
	if json.Unmarshal(raw, &m) != nil || m.Dir == "" || m.Sum != sum || m.GoModSum != modSum || (m.Origin != nil && m.Origin.Hash != "" && m.Origin.Hash != revision) {
		fail("seekfs %s module verification failed", version)
	}
	flags := "-s -w -X main.version=" + strings.TrimPrefix(version, "v") + " -X main.commit=" + revision
	cmd = exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags", flags, "-o", target, "./cmd/seekfs")
	work, err := os.MkdirTemp("", "deziromenu-seekfs-")
	if err != nil {
		fail("temp dir: %v", err)
	}
	if err := prepareSource(work, m.Dir); err != nil {
		os.RemoveAll(work)
		fail("prepare seekfs: %v", err)
	}
	// Include upstream licensing and an identifiable version resource alongside
	// our other staged executables. Generate resources only in the build copy.
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		os.RemoveAll(work)
		fail("%v", err)
	}
	for _, name := range []string{"LICENSE", "NOTICE.md"} {
		b, err := os.ReadFile(filepath.Join(work, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "seekfs-"+name), b, 0644)
		}
		if err != nil {
			os.RemoveAll(work)
			fail("include seekfs %s: %v", name, err)
		}
	}
	pkg := filepath.Join(work, "cmd", "seekfs")
	// Keep go run ../scripts/build_seekfs.go independent of the caller's cwd.
	gen := filepath.Join(work, "deziromenu_winres.go")
	if err := os.WriteFile(gen, resourceTool, 0600); err != nil {
		os.RemoveAll(work)
		fail("stage resource generator: %v", err)
	}
	res := exec.Command("go", "run", gen, "-seekfs-dir", pkg,
		"-icon", filepath.Join(pkg, "ui_frontend", "assets", "seekfs.ico"), "-version", strings.TrimPrefix(version, "v"))
	if out, err := res.CombinedOutput(); err != nil {
		os.RemoveAll(work)
		fail("generate seekfs resources: %v\n%s", err, out)
	}
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOOS=windows", "GOARCH="+*arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err = cmd.Run()
	if err == nil && *check {
		test := exec.Command("go", "test", "-mod=readonly", "-timeout", "8m", "-v", "-count=1", "-run", "^TestDeziroMenu", "./cmd/seekfs")
		test.Dir = work
		test.Env = append(cmd.Env, "DEZIROMENU_SEEKFS_PRIVATE=1", "SEEKFS_MEMORY_MODE=lowmem", "SEEKFS_CONTENT_SEARCH=0", "SEEKFS_CONTENT_SCOPE=off", "SEEKFS_GLOBAL_PLANNER=1")
		test.Stdout, test.Stderr = os.Stdout, os.Stderr
		err = test.Run()
	}
	os.RemoveAll(work)
	if err != nil {
		fail("build seekfs: %v", err)
	}
	fmt.Printf("Built seekfs %s (%s) for windows/%s\n", version, revision, *arch)
}
func fail(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...); os.Exit(1) }
