package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/idleheap"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"golang.org/x/text/encoding/htmlindex"
)

type configuration struct {
	Sources  []model.Source  `json:"sources"`
	Paused   map[string]bool `json:"paused,omitempty"`
	Revision uint64          `json:"policy_revision"`
	Epoch    uint64          `json:"content_epoch"`
	Names    []string        `json:"global_name_exclude_globs,omitempty"`
	Content  []string        `json:"global_content_exclude_globs"`
	Budget   int64           `json:"content_disk_budget_bytes"`
}

type Engine struct {
	remote                   endpoint
	walkEndpoint             endpoint
	mu                       sync.RWMutex
	id                       string
	owner                    model.OwnerMode
	started                  time.Time
	cfg                      configuration
	file, dir, exe, override string
	isolated                 bool
	profile                  SessionProfile
	protected                []string
	status                   map[string]model.IndexStatus
	helper                   model.NTFSHelperInfo
	routes                   []route
	generation               uint64
	seq                      uint64
	subs                     map[string]chan protocol.EngineEvent
	ctx                      context.Context
	cancel                   context.CancelFunc
	wake                     chan struct{}
	done                     chan struct{}
	buildCancel              context.CancelFunc
	rebuild                  map[string]string
	idleHeap                 *idleheap.Heap
	trimWorkingSet           bool
	idleRequested            bool
	standby                  *standbyRequest
	temporary                *temporaryWake
	resumePending            bool
	trimIdle                 bool
	unloadIdle               bool
	parked                   bool
	contentSleeping          bool
	resuming                 chan struct{}
	searches                 int
	// Process ownership is confined to the reconciliation goroutine.
	loading, maintaining, queryable, deltaOnly bool
	walk                                       *serviceProcess
	walkKey                                    string
	walkFailures                               map[string]error
	walkChecked                                bool
	probeTimeouts                              int
	missingContentProbes                       int
	managedKey                                 string
}

func Open(paths persistence.Paths, id string, owner model.OwnerMode, override string) (*Engine, error) {
	exe, _ := sibling("seekfs.exe")
	e, err := openWithService(paths, id, owner, override, exe)
	if err != nil {
		return nil, err
	}
	// Only the dedicated Windows daemon owns the process-wide GC policy.
	e.mu.Lock()
	e.idleHeap = &idleheap.Heap{}
	e.mu.Unlock()
	return e, nil
}
func openWithService(paths persistence.Paths, id string, owner model.OwnerMode, override, exe string) (*Engine, error) {
	if override != "" && !validPipe(override) {
		return nil, errors.New("expected a local seekfs named pipe")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{id: id, owner: owner, started: time.Now().UTC(), file: filepath.Join(paths.EngineStateDir, "seekfs_state.json"),
		dir: filepath.Join(paths.IndexCacheDir, "seekfs"), exe: exe, override: override,
		protected: []string{paths.ConfigDir, paths.StateDir, paths.EngineStateDir, paths.IconCacheDir, paths.IndexCacheDir, paths.RuntimeDir, paths.TempDir},
		status:    map[string]model.IndexStatus{}, subs: map[string]chan protocol.EngineEvent{}, rebuild: map[string]string{},
		ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	normal, err := persistence.ResolvePaths(persistence.PathOptions{})
	e.profile = SessionProfile(paths.PortableID)
	// Custom data directories without their own namespace cannot use
	// the installed session, regardless of which process started the daemon.
	e.isolated = e.profile == "" && (err != nil || !strings.EqualFold(paths.EngineStateDir, normal.EngineStateDir))
	if err := os.MkdirAll(e.dir, 0700); err != nil {
		cancel()
		return nil, err
	}
	if err := e.load(); err != nil {
		cancel()
		return nil, err
	}
	e.scheduleLocked()
	// Do not open a committed document database during a login or a
	// filename-only session. New roots and incomplete caches still build.
	e.contentSleeping = e.override == "" && cachedContent(e.cfg, e.dir)
	go e.run()
	return e, nil
}

func (e *Engine) load() error {
	// Migrate only logical roots and policies. DZN2 documents and USN checkpoints
	// are never interpreted as seekfs data. Preserve the old files for rollback.
	b, err := os.ReadFile(e.file)
	legacy := os.IsNotExist(err)
	if legacy {
		b, err = os.ReadFile(filepath.Join(filepath.Dir(e.file), "engine_state.json"))
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if err = json.Unmarshal(b, &e.cfg); err != nil {
			return fmt.Errorf("load seekfs sources: %w", err)
		}
	}
	if e.cfg.Paused == nil {
		e.cfg.Paused = make(map[string]bool)
	}
	if legacy && len(b) > 0 {
		var old struct {
			Runtimes map[string]struct {
				Paused bool `json:"paused"`
			} `json:"source_runtimes"`
		}
		if err := json.Unmarshal(b, &old); err != nil {
			return err
		}
		for _, src := range e.cfg.Sources {
			if old.Runtimes[src.SourceID].Paused {
				e.cfg.Paused[src.SourceID] = true
			}
		}
	}
	if e.cfg.Content == nil {
		e.cfg.Content = slices.Clone(model.DefaultContentExcludeGlobs)
	}
	if e.cfg.Budget <= 0 {
		e.cfg.Budget = model.DefaultResourceLimits().ContentDiskBudgetBytes
	}
	for i := range e.cfg.Sources {
		s := &e.cfg.Sources[i]
		if !filepath.IsAbs(s.NativeRoot) || s.SourceID == "" {
			return errors.New("invalid saved seekfs source")
		}
		if s.Mode == "" {
			s.Mode = model.SourceModeAuto
		}
		if fs, err := platform.ProbeFilesystem(s.NativeRoot); err == nil {
			s.FilesystemIdentity = fs
		}
		if legacy && s.ContentPolicy.Enabled && platform.IsDriveRoot(s.NativeRoot) && len(s.ContentPolicy.IncludePaths) == 0 {
			s.ContentPolicy.Enabled = false
			s.PendingRepair = true
		}
	}
	if legacy && len(e.cfg.Sources) > 0 {
		return e.save(e.cfg)
	}
	return nil
}
func (e *Engine) save(c configuration) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return persistence.WriteFileAtomic(e.file, b, 0600)
}

func (e *Engine) Close() error               { e.cancel(); <-e.done; return nil }
func (e *Engine) InstanceID() string         { return e.id }
func (e *Engine) OwnerMode() model.OwnerMode { return e.owner }
func (e *Engine) StartedAt() time.Time       { return e.started }
func (e *Engine) EventSeq() uint64           { e.mu.RLock(); defer e.mu.RUnlock(); return e.seq }
func (e *Engine) Subscribe(last uint64) (string, <-chan protocol.EngineEvent, uint64, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := uuid.NewString()
	ch := make(chan protocol.EngineEvent, 64)
	e.subs[id] = ch
	return id, ch, e.seq, last != 0 && last != e.seq
}
func (e *Engine) Unsubscribe(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ch, ok := e.subs[id]; ok {
		delete(e.subs, id)
		close(ch)
		return true
	}
	return false
}
func (e *Engine) sendLocked(topic string, value any) {
	e.seq++
	for _, ch := range e.subs {
		select {
		case ch <- protocol.EngineEvent{Seq: e.seq, Topic: topic, Payload: value}:
		default:
		}
	}
}
func (e *Engine) setStatusLocked(st model.IndexStatus) {
	if reflect.DeepEqual(e.status[st.SourceID], st) {
		return
	}
	e.status[st.SourceID] = st
	e.sendLocked(protocol.EventIndexStatus, st)
}
func (e *Engine) statusesLocked(id string) []model.IndexStatus {
	var out []model.IndexStatus
	for _, s := range e.cfg.Sources {
		if id == "" || id == s.SourceID {
			out = append(out, e.status[s.SourceID])
		}
	}
	return out
}
func (e *Engine) IndexStatus(id string) protocol.IndexStatusResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return protocol.IndexStatusResult{Statuses: e.statusesLocked(id), EventSeq: e.seq}
}
func (e *Engine) ListSources() protocol.SourcesListResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return protocol.SourcesListResult{EventSeq: e.seq, Sources: slices.Clone(e.cfg.Sources), Statuses: e.statusesLocked(""), GlobalNameExcludeGlobs: e.cfg.Names, GlobalContentExcludeGlobs: e.cfg.Content}
}

func (e *Engine) Capabilities() model.EngineCapabilities {
	e.mu.RLock()
	h := e.helper
	enabled := false
	for _, s := range e.cfg.Sources {
		if s.ContentPolicy.Enabled {
			enabled = true
		}
	}
	limits := model.DefaultResourceLimits()
	limits.ContentDiskBudgetBytes = e.cfg.Budget
	limits.ContentQueryDeadlineMS = maxSeekDeadlineMS
	e.mu.RUnlock()
	if !h.Available && !e.isolated && e.override == "" {
		// A settings action can start the session after the last status
		// refresh. Reconcile immediately only when a new pipe really exists.
		ctx, cancel := context.WithTimeout(e.ctx, 250*time.Millisecond)
		_, err := e.profile.sessionCall(ctx, sessionRequest{Action: "status"})
		cancel()
		if err == nil {
			e.mu.Lock()
			e.interruptStandbyLocked()
			e.notifyLocked()
			e.mu.Unlock()
		}
	}
	formats := []model.FormatCapability{{FormatID: "text", Group: "text", Supported: true, ExtractorID: "seekfs"}}
	for _, group := range []string{"html", "pdf", "ooxml"} {
		formats = append(formats, model.FormatCapability{FormatID: group, Group: group, Extensions: slices.Clone(richFormats[group]), Supported: true, ExtractorID: "seekfs"})
	}
	return model.EngineCapabilities{SupportedFormats: formats, OwnerMode: e.owner, Platform: "windows", Arch: runtime.GOARCH,
		SupportedScopes:           []model.SearchScope{model.ScopeAll, model.ScopeFiles, model.ScopeContent},
		SupportedFilters:          []string{"in", "kind", "type", "ext", "size", "modified"},
		SupportedSorts:            []model.SortOrder{model.SortRelevance, model.SortNameAsc, model.SortNameDesc, model.SortSizeAsc, model.SortSizeDesc, model.SortModifiedAsc, model.SortModifiedDesc},
		NTFSAccelerationAvailable: h.Available, NTFSHelper: &h, WatcherBackend: "seekfs service", ContentSearchEnabled: enabled, ResourceLimits: limits}
}
func memory() protocol.MemorySnapshot {
	// A cache-preserving standby request needs just one heap counter.
	// ReadMemStats would stop all goroutines and touch all per-P caches.
	m := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(m)
	s := platform.ProcessMemoryStats()
	return protocol.MemorySnapshot{PrivateBytes: s.PrivateBytes, WorkingSetBytes: s.WorkingSetBytes, GoHeapBytes: m[0].Value.Uint64()}
}
func (e *Engine) DiagnosticsSummary(unsanitized bool) model.DiagnosticsSummary {
	c := e.Capabilities()
	var heap runtime.MemStats
	runtime.ReadMemStats(&heap)
	m := platform.ProcessMemoryStats()
	processes := []model.ProcessUsage{m.Usage("deziromenud", os.Getpid())}
	e.mu.RLock()
	statuses := e.statusesLocked("")
	remote, walk := e.remote, e.walkEndpoint.pid
	e.mu.RUnlock()
	sample := func(pid int, name, role string) {
		if p, ok := platform.ServiceUsage(pid, name, role); ok {
			processes = append(processes, p)
		}
	}
	sample(walk, "seekfs.exe", "seekfs.walk")
	if remote.controller != 0 {
		sample(remote.controller, "deziromenud.exe", "seekfs.session")
		sample(remote.pid, "seekfs.exe", "seekfs.ntfs")
	} else if remote.pid != walk {
		sample(remote.pid, "seekfs.exe", "seekfs.external")
	}
	if !unsanitized {
		for i := range statuses {
			if statuses[i].ContentError != "" {
				statuses[i].ContentError = string(model.ErrBackendUnavailable)
			}
			if statuses[i].ErrorCode != "" {
				statuses[i].Reason = string(statuses[i].ErrorCode)
			}
		}
	}
	return model.DiagnosticsSummary{Version: model.CurrentVersionInfo(), InstanceID: e.id, OwnerMode: e.owner, UptimeSec: int64(time.Since(e.started).Seconds()), Sources: statuses,
		Processes: processes, Capabilities: model.Capability{Engine: &c},
		Memory: model.ResourceUsage{PrivateBytes: m.PrivateBytes, WorkingSetBytes: m.WorkingSetBytes, GoHeapBytes: heap.HeapAlloc, GoSysBytes: heap.Sys}, Sanitized: !unsanitized}
}
func (e *Engine) TrimMemoryWithParams(ctx context.Context, p protocol.MemoryTrimParams) (*protocol.MemoryTrimResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.PanelHidden {
		trim := p.ClearCaches || p.TrimWorkingSet
		unload := trim && p.ReleaseWorkers
		e.mu.Lock()
		// Standby stops replay, but does not guarantee the resident set
		// remains cold. Each later hide is a fresh release request, even if
		// the user only opened the launcher and never issued a query.
		// Coalesce duplicate deliveries while an attempt is still
		// pending. Losing the first acknowledgement would wake a
		// sleeping peer and also reset the retry backoff.
		changed := e.trimIdle != trim || e.unloadIdle != unload || e.trimWorkingSet != p.TrimWorkingSet
		if e.override == "" && (changed || !e.idleRequested && (trim || !e.parked)) {
			e.cancelStandbyLocked()
			e.stopTemporaryWakeLocked()
			e.idleRequested = true
			e.trimIdle = trim
			e.trimWorkingSet = p.TrimWorkingSet
			e.unloadIdle = unload
			e.notifyLocked()
		}
		e.mu.Unlock()
		// A hidden-panel request only schedules release. Trimming here would
		// make the reply and worker acknowledgements fault pages right back
		// in, even during a build or a query. Report the current snapshot,
		// never claim a deferred trim has already completed.
		if !trim || e.override == "" {
			m := memory()
			return &protocol.MemoryTrimResult{Before: m, After: m}, nil
		}
	}
	// Trim each private process from inside its own privilege boundary.
	// A PID or a third-party service alone is never a trim target.
	e.mu.RLock()
	walk, remote := e.walkEndpoint, e.remote
	e.mu.RUnlock()
	if !p.PanelHidden && (p.TrimWorkingSet || !p.ClearCaches) {
		var wg sync.WaitGroup
		hint := func(ep endpoint) {
			if ep.pid == 0 || ep.pipe == "" {
				return
			}
			wg.Go(func() {
				probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				_, _ = ep.call(probe, request{Command: "info", MenuIdle: true})
			})
		}
		hint(walk)
		if remote.controller > 0 {
			hint(remote)
		}
		wg.Wait()
	}
	before := memory()
	debug.FreeOSMemory()
	trimmed := (p.TrimWorkingSet || !p.ClearCaches) && platform.TrimProcessWorkingSet() == nil
	return &protocol.MemoryTrimResult{Before: before, After: memory(), WorkingSetTrimmed: trimmed}, nil
}

func initialStatus(s model.Source, paused bool) model.IndexStatus {
	st := model.IndexStatus{SourceID: s.SourceID, Incarnation: s.Incarnation, State: model.SourceStateScanning, Stage: model.IndexStageScanning, RequestedMode: s.Mode, Mode: s.Mode, PolicyRevision: s.PolicyRevision, ContentEpoch: s.ContentEpoch,
		Coverage: model.Coverage{Building: true, State: model.CoverageBuilding}}
	if paused || !s.NamePolicy.Enabled && !s.ContentPolicy.Enabled {
		st.State = model.SourceStatePaused
		st.Stage = ""
		st.Coverage = model.Coverage{State: model.CoverageUnconfigured}
	}
	return st
}
func (e *Engine) notifyLocked() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) scheduleLocked() {
	// A policy update while asleep may require new indexes. Return to
	// standby as soon as they are ready unless a search arrives first.
	e.interruptStandbyLocked()
	e.resumePending = true
	e.contentSleeping = false
	if e.buildCancel != nil {
		e.buildCancel()
	}
	for _, s := range e.cfg.Sources {
		e.setStatusLocked(initialStatus(s, e.cfg.Paused[s.SourceID]))
	}
	e.notifyLocked()
}
func (e *Engine) commitLocked(cfg configuration) error {
	cfg.Revision++
	if err := e.save(cfg); err != nil {
		return model.NewError(model.ErrInternal, err.Error())
	}
	for _, s := range cfg.Sources {
		i := e.cfg.index(s.SourceID)
		if i < 0 || !s.ContentPolicy.Enabled || !e.cfg.Sources[i].ContentPolicy.Enabled {
			continue
		}
		if shared.ComputeContentProfileHash(e.cfg.Sources[i].ContentPolicy) != shared.ComputeContentProfileHash(s.ContentPolicy) && e.rebuild[s.SourceID] == "" {
			// seekfs can reconcile a selection change incrementally, but a
			// different decoding policy also invalidates unchanged files.
			e.rebuild[s.SourceID] = "content"
		}
	}
	e.cfg = cfg
	// Never hand out a hit/snippet from an obsolete extraction policy.
	e.routes = nil
	e.generation++
	e.scheduleLocked()
	e.sendLocked(protocol.EventSourceChanged, map[string]any{"policy_revision": cfg.Revision})
	return nil
}
func (c configuration) index(id string) int {
	return slices.IndexFunc(c.Sources, func(s model.Source) bool { return s.SourceID == id })
}

func validate(s model.Source, srcs []model.Source) error {
	if s.Mode != model.SourceModeAuto && s.Mode != model.SourceModeNTFSAccelerated && s.Mode != model.SourceModeDirectoryWalk {
		return model.NewError(model.ErrInvalidQuery, "unknown source mode")
	}
	if !s.ContentPolicy.Enabled {
		return nil
	}
	if enc := strings.TrimSpace(s.ContentPolicy.ExplicitEncoding); enc != "" && !strings.EqualFold(enc, "auto") && !strings.EqualFold(enc, "none") {
		if _, err := htmlindex.Get(enc); err != nil {
			return model.NewError(model.ErrEncodingUnsupported, "unsupported text encoding")
		}
	}
	for _, group := range s.ContentPolicy.FormatGroups {
		if group != "text" && len(richFormats[group]) == 0 {
			return model.NewError(model.ErrFormatUnsupported, "unsupported content format group")
		}
	}
	roots := contentRoots(s)
	if len(roots) == 0 {
		return model.NewError(model.ErrContentNotConfigured, "Choose a folder for content search. Drive roots are filename-only.")
	}
	for _, root := range roots {
		if !filepath.IsAbs(root) || !platform.PathUnderRoot(root, s.NativeRoot, s.FilesystemIdentity.CaseSensitive) || platform.IsDriveRoot(root) || strings.ContainsAny(root, ";\"") {
			return model.NewError(model.ErrInvalidQuery, "choose explicit content folders inside this source")
		}
	}
	return shared.DetectContentProfileConflict(s, srcs)
}
func contentRoots(s model.Source) []string {
	if !s.ContentPolicy.Enabled {
		return nil
	}
	if len(s.ContentPolicy.IncludePaths) > 0 {
		return s.ContentPolicy.IncludePaths
	}
	if !platform.IsDriveRoot(s.NativeRoot) {
		return []string{s.NativeRoot}
	}
	return nil
}

func (e *Engine) AddSource(p protocol.SourcesAddParams) (protocol.SourcesAddResult, error) {
	var out protocol.SourcesAddResult
	if !filepath.IsAbs(p.NativeRoot) || strings.HasPrefix(p.NativeRoot, `\\.\`) {
		return out, model.NewError(model.ErrInvalidQuery, "expected an absolute directory path")
	}
	root := filepath.Clean(p.NativeRoot)
	fs, err := platform.ProbeFilesystem(root)
	if err != nil {
		return out, model.NewError(model.ErrSourceOffline, err.Error())
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return out, model.NewError(model.ErrSourceOffline, "folder unavailable")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	for _, s := range cfg.Sources {
		if strings.EqualFold(s.NativeRoot, root) {
			return out, model.NewError(model.ErrConflict, "this folder is already configured")
		}
	}
	if p.Mode == "" {
		p.Mode = model.SourceModeAuto
	}
	if p.DisplayName == "" {
		p.DisplayName = filepath.Base(root)
	}
	if platform.IsDriveRoot(root) && len(p.NamePolicy.ExcludePaths)+len(p.NamePolicy.ExcludeGlobs) == 0 {
		p.NamePolicy.ExcludePaths, p.NamePolicy.ExcludeGlobs = platform.DefaultDriveExclusions(root)
	}
	now := time.Now().UTC()
	s := model.Source{SourceID: "src_" + uuid.NewString()[:12], NativeRoot: root, FilesystemIdentity: fs, DisplayName: p.DisplayName, Mode: p.Mode,
		NamePolicy: p.NamePolicy, ContentPolicy: p.ContentPolicy, CreatedAt: now, UpdatedAt: now, Incarnation: cfg.Revision + 1, PolicyRevision: cfg.Revision + 1, ContentEpoch: cfg.Epoch}
	if err := validate(s, cfg.Sources); err != nil {
		return out, err
	}
	cfg.Sources = append(slices.Clone(cfg.Sources), s)
	if err := e.commitLocked(cfg); err != nil {
		return out, err
	}
	return protocol.SourcesAddResult{Source: s, Status: e.status[s.SourceID], JobID: uuid.NewString()}, nil
}
func (e *Engine) UpdateSource(p protocol.SourcesUpdateParams) (protocol.SourcesUpdateResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out protocol.SourcesUpdateResult
	cfg := e.cfg
	i := cfg.index(p.SourceID)
	if i < 0 {
		return out, model.NewError(model.ErrNotFound, "unknown source")
	}
	s := cfg.Sources[i]
	if p.DisplayName != nil {
		s.DisplayName = *p.DisplayName
	}
	if p.NamePolicy != nil {
		s.NamePolicy = *p.NamePolicy
	}
	if p.Mode != nil {
		s.Mode = *p.Mode
	}
	if p.ContentPolicy != nil {
		s.ContentPolicy = *p.ContentPolicy
		s.PendingRepair = false
	}
	if err := validate(s, cfg.Sources); err != nil {
		return out, err
	}
	if !reflect.DeepEqual(s, cfg.Sources[i]) {
		cfg.Sources = slices.Clone(cfg.Sources)
		s.PolicyRevision = cfg.Revision + 1
		s.UpdatedAt = time.Now().UTC()
		cfg.Sources[i] = s
		if err := e.commitLocked(cfg); err != nil {
			return out, err
		}
		out.JobID = uuid.NewString()
	}
	out.Source = s
	out.Status = e.status[s.SourceID]
	return out, nil
}
func (e *Engine) RemoveSource(id string) (protocol.SourcesRemoveResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	i := cfg.index(id)
	if i < 0 {
		return protocol.SourcesRemoveResult{}, model.NewError(model.ErrNotFound, "unknown source")
	}
	cfg.Sources = slices.Delete(slices.Clone(cfg.Sources), i, i+1)
	cfg.Paused = clonePaused(cfg.Paused)
	delete(cfg.Paused, id)
	if err := e.commitLocked(cfg); err != nil {
		return protocol.SourcesRemoveResult{}, err
	}
	delete(e.status, id)
	return protocol.SourcesRemoveResult{Removed: true, PolicyRevision: e.cfg.Revision}, nil
}
func clonePaused(in map[string]bool) map[string]bool {
	m := map[string]bool{}
	for k, v := range in {
		if v {
			m[k] = true
		}
	}
	return m
}
func (e *Engine) control(id, op string) protocol.IndexControlResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	cfg.Paused = clonePaused(cfg.Paused)
	for _, s := range cfg.Sources {
		if id != "" && s.SourceID != id {
			continue
		}
		switch op {
		case "pause":
			cfg.Paused[s.SourceID] = true
		case "resume":
			delete(cfg.Paused, s.SourceID)
		default:
			e.rebuild[s.SourceID] = op
		}
	}
	if err := e.commitLocked(cfg); err != nil {
		for _, st := range e.statusesLocked(id) {
			st.State = model.SourceStateError
			st.Reason = err.Error()
			st.ErrorCode = model.ErrInternal
			e.setStatusLocked(st)
		}
	}
	return protocol.IndexControlResult{JobID: uuid.NewString(), Statuses: e.statusesLocked(id)}
}
func (e *Engine) PauseIndex(id string) protocol.IndexControlResult  { return e.control(id, "pause") }
func (e *Engine) ResumeIndex(id string) protocol.IndexControlResult { return e.control(id, "resume") }
func (e *Engine) RebuildIndex(id, scope string) protocol.IndexControlResult {
	if scope == "" {
		scope = "all"
	}
	return e.control(id, scope)
}

func (e *Engine) ConfigureContent(p protocol.ContentConfigureParams) (protocol.ContentConfigureResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out protocol.ContentConfigureResult
	cfg := e.cfg
	cfg.Sources = slices.Clone(cfg.Sources)
	updates, err := shared.PlanContentPolicies(cfg.Sources, p.SourceID, p.ContentPolicy)
	if err != nil {
		return out, err
	}
	if p.ContentDiskBudgetBytes != nil {
		if *p.ContentDiskBudgetBytes <= 0 {
			return out, model.NewError(model.ErrInvalidQuery, "content budget must be positive")
		}
		cfg.Budget = *p.ContentDiskBudgetBytes
	}
	if p.GlobalContentExcludeGlobs != nil {
		cfg.Content = slices.Clone(p.GlobalContentExcludeGlobs)
	}
	for i := range cfg.Sources {
		src := &cfg.Sources[i]
		if cp, ok := updates[src.SourceID]; ok {
			src.ContentPolicy = cp
			src.PendingRepair = false
			src.PolicyRevision = cfg.Revision + 1
			src.UpdatedAt = time.Now().UTC()
		}
	}
	for _, src := range cfg.Sources {
		if _, ok := updates[src.SourceID]; !ok {
			continue
		}
		if err := validate(src, cfg.Sources); err != nil {
			return out, err
		}
		if out.Source == nil {
			out.Source = &src
		}
	}
	if err := e.commitLocked(cfg); err != nil {
		return out, err
	}
	out.PolicyRevision = e.cfg.Revision
	out.ContentEpoch = e.cfg.Epoch
	out.JobID = uuid.NewString()
	return out, nil
}

func (e *Engine) ClearContent(id string) (protocol.ContentClearResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	if id != "" && cfg.index(id) < 0 {
		return protocol.ContentClearResult{}, model.NewError(model.ErrNotFound, "unknown source")
	}
	cfg.Sources = slices.Clone(cfg.Sources)
	cfg.Epoch++
	for i, src := range cfg.Sources {
		if id == "" || src.SourceID == id {
			cfg.Sources[i].ContentPolicy.Enabled = false
			cfg.Sources[i].ContentEpoch = cfg.Epoch
			e.rebuild[src.SourceID] = "content"
		}
	}
	if err := e.commitLocked(cfg); err != nil {
		return protocol.ContentClearResult{}, err
	}
	return protocol.ContentClearResult{ContentEpoch: cfg.Epoch, JobID: uuid.NewString()}, nil
}
