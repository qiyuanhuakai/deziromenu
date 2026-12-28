package seekfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"golang.org/x/sys/windows"
)

// A managed service is our own seekfs.exe, always in a private job. The
// elevated job belongs to the session process, never to the launcher's job.
type serviceProcess struct {
	endpoint
	job  windows.Handle
	cmd  *exec.Cmd
	done chan struct{}
}

func currentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}
func sibling(name string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	p := filepath.Join(filepath.Dir(exe), name)
	f, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !f.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", name)
	}
	return p, nil
}

type serviceOptions struct {
	exe, dir                       string
	dbs, cached                    []string
	volumes, rebuild               []string
	roots, exclude, skip, walkSkip []string
	formats                        []string
	profiles                       []directoryProfile
	profileJSON                    string
	budget                         int64
}

func (o serviceOptions) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.exe, args...)
	cmd.Dir = o.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS}
	// Never inherit automatic Git discovery, remote listeners or plugin settings.
	for _, s := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(s), "SEEKFS_") && !strings.HasPrefix(strings.ToUpper(s), "DEZIROMENU_SEEKFS_") {
			cmd.Env = append(cmd.Env, s)
		}
	}
	enable, scope := "0", "off"
	if len(o.roots) > 0 {
		enable, scope = "1", "explicit"
	} else {
		// Filename search uses the same case-insensitive literal spelling as
		// DZN2. SeekFS accent folding builds a list by reading every name
		// on the first plain query. Keep content search and fuzzy mode separate.
		cmd.Env = append(cmd.Env, "SEEKFS_FOLD=0")
	}
	cmd.Env = append(cmd.Env, "DEZIROMENU_SEEKFS_PRIVATE=1", "GOMAXPROCS=2", "SEEKFS_DIR="+o.dir, "SEEKFS_MEMORY_MODE=lowmem", "SEEKFS_STARTUP_WORKERS=1",
		"SEEKFS_GLOBAL_PLANNER=1", "SEEKFS_CONTENT_SEARCH="+enable, "SEEKFS_CONTENT_SCOPE="+scope,
		"DEZIROMENU_SEEKFS_VOLUMES="+strings.Join(o.volumes, ";"), "DEZIROMENU_SEEKFS_REBUILD="+strings.Join(o.rebuild, ";"),
		"DEZIROMENU_SEEKFS_WALK_CACHED="+strings.Join(o.cached, ";"),
		"DEZIROMENU_SEEKFS_WALK_EXCLUDE="+strings.Join(o.walkSkip, ";"), "DEZIROMENU_SEEKFS_PROFILES="+o.profileJSON,
		"SEEKFS_CONTENT_WORKTREES=off", "SEEKFS_CONTENT_ROOTS="+strings.Join(o.roots, ";"),
		"SEEKFS_CONTENT_EXCLUDE="+strings.Join(o.exclude, ";"), "SEEKFS_CONTENT_SKIP="+strings.Join(o.skip, ";"),
		"SEEKFS_CONTENT_BUDGET_BYTES="+strconv.FormatInt(o.budget, 10))
	// Keep the active budget separate from the inherited GOMEMLIMIT. The
	// private worker honors the stricter of the two during indexing and
	// must also respect an explicit caller limit while parked.
	if len(o.volumes) > 0 {
		cmd.Env = append(cmd.Env, "DEZIROMENU_SEEKFS_ACTIVE_MIB=736")
	} else if len(o.roots) > 0 {
		cmd.Env = append(cmd.Env, "DEZIROMENU_SEEKFS_ACTIVE_MIB=192")
	}
	return cmd
}

// These are the registered container extractors selected by the GUI.
// With text enabled seekfs also sniffs plain UTF-8 files without extensions.
var richFormats = map[string][]string{
	"html":  {"html", "htm", "xhtml"},
	"pdf":   {"pdf"},
	"ooxml": {"docx", "xlsx", "pptx", "docm", "xlsm", "pptm"},
}

// The seekfs process shares one physical index across nested locations.
// Keep directory-specific filters independent even when the union contains
// both plain text and a different set of container formats.
type directoryProfile struct {
	Root, Source                                     string
	Skip, Extensions                                 []string
	Text                                             bool
	Encoding                                         string
	PlainRaw, PlainText, ContainerRaw, ContainerText int64
}

func (o *serviceOptions) addContentFolder(s model.Source, root string) {
	cp := s.ContentPolicy
	groups := cp.FormatGroups
	if len(groups) == 0 {
		groups = model.DefaultContentPolicy().FormatGroups
	}
	r := directoryProfile{
		Root: root, Source: s.NativeRoot, Skip: append(slices.Clone(cp.ExcludePaths), cp.ExcludeGlobs...),
		Text: slices.Contains(groups, "text"), Encoding: cp.ExplicitEncoding,
		PlainRaw: cp.MaxPlainRawBytes, PlainText: cp.MaxPlainTextBytes,
		ContainerRaw: cp.MaxContainerRawBytes, ContainerText: cp.MaxContainerTextBytes,
	}
	for _, g := range groups {
		for _, ext := range richFormats[g] {
			r.Extensions = append(r.Extensions, "."+ext)
		}
	}
	o.profiles = append(o.profiles, r)
	o.formats = append(o.formats, groups...)
	o.roots = append(o.roots, root)
}

func (o *serviceOptions) finalizeProfiles() error {
	if len(o.profiles) == 0 {
		return nil
	}
	slices.SortStableFunc(o.profiles, func(a, b directoryProfile) int {
		if len(a.Root) != len(b.Root) {
			return len(b.Root) - len(a.Root)
		}
		return len(b.Source) - len(a.Source)
	})
	b, err := json.Marshal(o.profiles)
	if err != nil {
		return err
	}
	o.profileJSON = string(b)
	return nil
}
func (o serviceOptions) config() []byte {
	config := "# DeziroMenu private seekfs service\n[content]\ngit = false\n"
	if len(o.roots) == 0 {
		return []byte(config + "mode = \"off\"\n")
	}
	config += "mode = \"explicit\"\n"
	if len(o.formats) > 0 && !slices.Contains(o.formats, "text") {
		var exts []string
		for _, group := range o.formats {
			for _, ext := range richFormats[group] {
				exts = append(exts, strconv.Quote(ext))
			}
		}
		if len(exts) == 0 {
			exts = []string{`"__none__"`}
		}
		config += "exts = [" + strings.Join(exts, ",") + "]\n"
	}
	return []byte(config)
}

// The private startup file only describes content policy. It is shared
// across cold starts. Compare at most the size of our own generated data
// and never reuse a reparse point or a hard link.
func sameServiceConfig(path string, data []byte) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var st windows.ByHandleFileInformation
	const ignore = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE
	if windows.GetFileInformationByHandle(h, &st) != nil || st.FileAttributes&ignore != 0 || st.NumberOfLinks != 1 || st.FileSizeHigh != 0 || int(st.FileSizeLow) != len(data) {
		return false
	}
	buf := make([]byte, len(data))
	var n uint32
	return windows.ReadFile(h, buf, &n, nil) == nil && int(n) == len(data) && bytes.Equal(buf, data)
}
func (o serviceOptions) ensureConfig(path string) error {
	data := o.config()
	if err := persistence.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	if sameServiceConfig(path, data) {
		return nil
	}
	return persistence.WriteFileAtomic(path, data, 0600)
}
func startService(ctx context.Context, o serviceOptions) (*serviceProcess, error) {
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	cfg := filepath.Join(o.dir, "seekfs.toml")
	// Volume selection is passed explicitly every time. A previous
	// process's settings must never reactivate a paused or removed drive.
	if err := o.ensureConfig(cfg); err != nil {
		return nil, err
	}
	pipe := "\\\\.\\pipe\\deziromenu-seekfs-" + uuid.NewString()
	args := []string{"service", "-lowmem", "-config", cfg, "-pipe", pipe, "-sddl", "D:P(A;;GA;;;" + sid + ")S:(ML;;NW;;;ME)"}
	for _, db := range o.dbs {
		args = append(args, "-db", db)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	cmd := o.command(ctx, args...)
	if err = cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	proc := &serviceProcess{endpoint: endpoint{pipe: pipe, pid: cmd.Process.Pid}, job: job, cmd: cmd, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(proc.done) }()
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(proc.pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		proc.stop()
		return nil, fmt.Errorf("bind seekfs service: %w", err)
	}
	ready, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if info, err := proc.info(ready); info.PID == proc.pid {
			// An explicit load error is different from a pipe that hasn't
			// started. Let the walk controller repair its private databases.
			if err == nil && (info.Loading || len(o.dbs) == 0 || len(o.volumes) > 0 || len(info.DBs) > 0) || !info.OK && len(o.dbs) > 0 {
				return proc, nil
			}
			if err != nil {
				proc.stop()
				return nil, err
			}
		}
		select {
		case <-proc.done:
			proc.stop()
			return nil, errors.New("seekfs exited before opening its service pipe")
		case <-ready.Done():
			proc.stop()
			return nil, fmt.Errorf("seekfs did not start: %w", ready.Err())
		case <-time.After(80 * time.Millisecond):
		}
	}
}

func (p *serviceProcess) stop() {
	if p == nil || p.job == 0 {
		return
	}
	_ = windows.CloseHandle(p.job)
	p.job = 0
	_ = p.cmd.Process.Kill()
	<-p.done
}
