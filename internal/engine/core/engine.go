package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	defaultDomainID           = "dom_local"
	maxPendingWatchEvents     = 2048
	maxEventHistory           = 512
	defaultDebounceInterval   = 400 * time.Millisecond
	minOverflowRescanCooldown = 60 * time.Second
	diskReserveSafetyBytes    = 64 << 20 // Keep 64 MiB headroom for atomic manifest/revocation commits
)

// Options configures a DeziroMenu Engine instance.
type Options struct {
	InstanceID            string
	OwnerMode             model.OwnerMode
	StateDir              string
	IndexDir              string
	ProtectedPaths        []string
	Extractor             ContentExtractor
	NTFSHelperClient      *ntfshelper.HelperClient
	Limits                model.ResourceLimits
	DebounceWindow        time.Duration
	DeltaCompactThreshold int
	DeltaCompactQuiet     time.Duration
	NTFSProbeTTL          time.Duration
	IdleTrimDelay         time.Duration
	DisableWatchers       bool
}

// EngineEvent is broadcast to IPC subscribers with a monotonically increasing Seq.
type EngineEvent struct {
	Seq     uint64
	Topic   string
	Payload any
}

type persistedSourceRuntime struct {
	SourceID         string                        `json:"source_id"`
	LastMode         model.SourceMode              `json:"last_mode,omitempty"`
	LastIndexedCount int64                         `json:"last_indexed_count,omitempty"`
	LastReadyUnix    int64                         `json:"last_ready_unix,omitempty"`
	NTFSCheckpoint   *ntfshelper.JournalCheckpoint `json:"ntfs_checkpoint,omitempty"`
}

type persistedEngineState struct {
	SchemaVersion             int                               `json:"schema_version"`
	PolicyRevision            uint64                            `json:"policy_revision"`
	ContentEpoch              uint64                            `json:"content_epoch"`
	NextIncarnation           uint64                            `json:"next_incarnation"`
	Sources                   []model.Source                    `json:"sources"`
	SourceRuntimes            map[string]persistedSourceRuntime `json:"source_runtimes,omitempty"`
	GlobalNameExcludeGlobs    []string                          `json:"global_name_exclude_globs,omitempty"`
	GlobalContentExcludeGlobs []string                          `json:"global_content_exclude_globs,omitempty"`
	ContentDiskBudgetBytes    int64                             `json:"content_disk_budget_bytes"`
	MaxExtractWorkers         int                               `json:"max_extract_workers"`
}

type sourceRuntime struct {
	source          model.Source
	status          model.IndexStatus
	watcher         platform.Watcher
	watchCancel     context.CancelFunc
	ntfsCheckpoint  *ntfshelper.JournalCheckpoint
	ntfsFallbackAt  time.Time
	hasDiskCache    bool
	lastReadyUnix   int64
	scanning        atomic.Bool
	rescanQueued    atomic.Bool
	scanCancel      context.CancelFunc
	dirtySubtrees   map[string]struct{}
	dirtyPaths      map[string]struct{}
	dirtyFull       bool
	overflowPending bool
	lastFullScan    time.Time
	pausedDirty     bool
	pausedEvents    int
}

type contentTask struct {
	entryOpaqueID     string
	fileRef           model.FileRef
	nativePath        string
	allowedRoot       string
	sourceID          string
	sourceIncarnation uint64
	policyRevision    uint64
	contentEpoch      uint64
	profileHash       string
	policy            model.ContentPolicy
}

// Engine is the seekfs-derived cross-platform indexing and search core (Spec §6, §7, §11, §15, §16).
type Engine struct {
	instanceID     string
	ownerMode      model.OwnerMode
	startedAt      time.Time
	stateDir       string
	indexDir       string
	protectedPaths []string
	limits         model.ResourceLimits
	debounceWindow time.Duration
	disableWatch   bool

	extractor  ContentExtractor
	ntfsClient *ntfshelper.HelperClient
	indexLock  platform.FileLock

	// Throttled live NTFS helper probe cache (v0.1.3: immediate auto-switch when helper starts).
	ntfsProbeMu   sync.Mutex
	ntfsProbeAt   time.Time
	ntfsProbeTTL  time.Duration
	ntfsLastState ntfshelper.HelperStatus
	ntfsHasProbe  bool

	mu                        sync.RWMutex
	sources                   map[string]*sourceRuntime
	globalNameExcludeGlobs    []string
	globalContentExcludeGlobs []string
	policyRevision            uint64
	contentEpoch              uint64
	nextIncarnation           uint64
	generation                uint64

	// Transient working entry map hydrated ONLY during mutations and dropped ONLY AFTER
	// publishSnapshot() swaps e.currentSnap and verifies entriesDirtySeq is unchanged (v0.1.0).
	entries             map[string]*IndexedEntry // nil at rest!
	entriesDirtySeq     uint64
	publishedEntriesSeq uint64
	currentNameShard   string
	currentNameSHA256  string
	currentNameCount   int
	contentDirty       bool

	// Content index records & posting text cache (only tokens/trigrams persisted, never raw fulltext via IPC).
	contentDocs  map[string]*model.ContentDocument // key: OpaqueEntryID
	contentTexts map[string]string                 // bounded folded text map cleared on content disable/clear
	contentBytes int64

	// Immutable ref-counted snapshots: current + at most 1 retired old generation (Spec IDX-003, AC-QRY-08).
	snapMu      sync.RWMutex
	currentSnap *Snapshot
	oldSnap     *Snapshot

	// Lightweight in-memory live watcher delta overlay + deferred compaction (v0.1.2).
	deltaCompactThreshold int
	deltaCompactQuiet     time.Duration
	deltaMu               sync.RWMutex
	delta                 deltaState
	compactions           atomic.Uint64
	fullPublishes         atomic.Uint64

	// Bounded LRU caches (32 MiB filename, 32 MiB content/snippet; Spec §15.2).
	nameQueryCache *BoundedByteCache[[]uint32]
	snippetCache   *BoundedByteCache[[]model.Snippet]

	// Bounded coalescing content extraction queue (Spec §15.2, AC-MEM-04).
	taskMu              sync.Mutex
	taskQueue           map[string]contentTask // coalesced by entryOpaqueID
	taskOrder           []string
	taskSignal          chan struct{}
	taskLogSize         int64
	contentBusy         bool
	contentDirtyPublish bool

	// Error counters for diagnostics.
	errMu       sync.Mutex
	errorCounts map[model.ErrorCode]int

	// Event bus with monotonic sequence number for subscriber resync (Spec §13.4).
	evMu          sync.Mutex
	eventSeq      uint64
	eventHistory  []EngineEvent
	subscribers   map[string]chan EngineEvent
	nextSubID     uint64

	// Service lifecycle & automatic idle memory trim (v0.1.6).
	ctx              context.Context
	cancel           context.CancelFunc
	wg               sync.WaitGroup
	inFlightScans    atomic.Int32
	closed           atomic.Bool
	publishMu        sync.Mutex
	indexDisk        atomic.Int64
	idleTrimDelay    time.Duration
	lastActivityUnix atomic.Int64
	idleTrimDone     atomic.Bool
	idleTrimCount    atomic.Uint64
}

// Open initializes the Engine, acquires its exclusive index lock, cleans up ONLY own uncommitted
// temporary files, restores persisted state & latest consistent manifest, and starts background workers.
func Open(opts Options) (*Engine, error) {
	if opts.StateDir == "" || opts.IndexDir == "" {
		return nil, fmt.Errorf("core.Open: StateDir and IndexDir are required")
	}
	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	if err := os.MkdirAll(opts.IndexDir, 0o700); err != nil {
		return nil, fmt.Errorf("create index dir: %w", err)
	}

	idxLock, err := platform.AcquireFileLock(filepath.Join(opts.IndexDir, "index.lock"), false)
	if err != nil {
		return nil, fmt.Errorf("acquire index lock: %w", err)
	}

	// IDX-003: Clean up ONLY uncommitted temp files with TempFilePrefix; never touch unknown files.
	_, _ = CleanupOwnTempFiles(opts.IndexDir)

	limits := opts.Limits
	if limits.FilenameCacheBytes <= 0 {
		limits = model.DefaultResourceLimits()
		limits.FilenameCacheBytes = 4 << 20 // 4 MiB lean default filename query cache (v0.1.6)
	}
	if opts.InstanceID == "" {
		opts.InstanceID = uuid.NewString()
	}
	if opts.OwnerMode == "" {
		opts.OwnerMode = model.OwnerModeDaemon
	}
	if opts.Extractor == nil {
		opts.Extractor = NewBuiltinFallbackExtractor()
	}
	debounce := opts.DebounceWindow
	if debounce <= 0 {
		debounce = defaultDebounceInterval
	}
	compactThreshold := opts.DeltaCompactThreshold
	if compactThreshold <= 0 {
		compactThreshold = defaultDeltaCompactThreshold
	}
	compactQuiet := opts.DeltaCompactQuiet
	if compactQuiet <= 0 {
		compactQuiet = defaultDeltaCompactQuiet
	}

	protected := []string{platform.NormalizeRootPath(opts.StateDir), platform.NormalizeRootPath(opts.IndexDir)}
	for _, pp := range opts.ProtectedPaths {
		if pp != "" {
			normPP := platform.NormalizeRootPath(pp)
			if !containsString(protected, normPP) {
				protected = append(protected, normPP)
			}
		}
	}

	ntfsCli := opts.NTFSHelperClient
	if ntfsCli == nil && runtime.GOOS == "windows" {
		ntfsCli = ntfshelper.NewHelperClient(ntfshelper.DefaultPipeName)
	}

	ntfsProbeTTL := opts.NTFSProbeTTL
	if ntfsProbeTTL <= 0 {
		ntfsProbeTTL = defaultNTFSProbeTTL
	}
	idleTrimDelay := opts.IdleTrimDelay
	if idleTrimDelay <= 0 {
		idleTrimDelay = defaultIdleTrimDelay
	}

	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		instanceID:                opts.InstanceID,
		ownerMode:                 opts.OwnerMode,
		startedAt:                 time.Now().UTC(),
		stateDir:                  opts.StateDir,
		indexDir:                  opts.IndexDir,
		protectedPaths:            protected,
		limits:                    limits,
		debounceWindow:            debounce,
		deltaCompactThreshold:     compactThreshold,
		deltaCompactQuiet:         compactQuiet,
		delta:                     newDeltaState(0),
		disableWatch:              opts.DisableWatchers,
		extractor:                 opts.Extractor,
		ntfsClient:                ntfsCli,
		ntfsProbeTTL:              ntfsProbeTTL,
		idleTrimDelay:             idleTrimDelay,
		indexLock:                 idxLock,
		sources:                   make(map[string]*sourceRuntime),
		globalContentExcludeGlobs: append([]string(nil), model.DefaultContentExcludeGlobs...),
		contentDocs:               make(map[string]*model.ContentDocument),
		contentTexts:              make(map[string]string),
		nameQueryCache:            NewBoundedByteCache[[]uint32](limits.FilenameCacheBytes),
		snippetCache:              NewBoundedByteCache[[]model.Snippet](limits.ContentCacheBytes),
		taskQueue:                 make(map[string]contentTask),
		taskSignal:                make(chan struct{}, 1),
		errorCounts:               make(map[model.ErrorCode]int),
		subscribers:               make(map[string]chan EngineEvent),
		ctx:                       ctx,
		cancel:                    cancel,
	}

	// Load persisted engine state if present.
	if err := e.loadState(); err != nil && !os.IsNotExist(err) {
		_ = idxLock.Release()
		cancel()
		return nil, fmt.Errorf("load engine state: %w", err)
	}

	// Load last committed index generation if present.
	// If legacy v1 shard is detected (Spec §17.1 AC-REL-01), clean old shards and auto-rebuild cleanly in v2 format.
	// If corrupt or incompatible future version, mark sources Corrupt without overwriting user data (AC-IDX-02).
	if err := e.loadCommittedGeneration(); err != nil {
		if errors.Is(err, ErrLegacyIndexFormat) {
			e.cleanLegacyShards()
			e.mu.Lock()
			for _, sr := range e.sources {
				sr.status.State = model.SourceStateCatchingUp
				sr.status.ErrorCode = ""
				sr.status.Reason = "upgrading index format from v1 to compact binary v2"
			}
			e.mu.Unlock()
		} else {
			e.recordError(model.ErrIndexCorrupt)
			e.mu.Lock()
			for _, sr := range e.sources {
				sr.status.State = model.SourceStateCorrupt
				sr.status.ErrorCode = model.ErrIndexCorrupt
				sr.status.Reason = err.Error()
			}
			e.mu.Unlock()
		}
		e.snapMu.Lock()
		e.currentSnap = NewEmptySnapshot(0, e.policyRevision, e.contentEpoch)
		e.snapMu.Unlock()
	}

	// Sync delta base generation with loaded snapshot.
	e.deltaMu.Lock()
	e.delta.resetLocked(e.generation)
	e.deltaMu.Unlock()
	e.lastActivityUnix.Store(time.Now().UnixNano())

	// Start bounded content extraction worker goroutine and deferred quiet-period delta compactor.
	e.wg.Add(2)
	go e.contentWorkerLoop()
	go e.deltaCompactionLoop()

	// Start watchers and startup bounded metadata reconciliation for existing sources (Spec IDX-004, AC-IDX-04).
	e.startExistingSources()

	return e, nil
}

// Close gracefully commits checkpoints, stops watchers/workers, closes extractor, unmaps snapshots, and releases lock.
func (e *Engine) Close() error {
	if e == nil || !e.closed.CompareAndSwap(false, true) {
		return nil
	}

	// Stop all watchers first so no new live deltas arrive during final compaction.
	e.mu.Lock()
	for _, sr := range e.sources {
		if sr.watchCancel != nil {
			sr.watchCancel()
		}
		if sr.watcher != nil {
			_ = sr.watcher.Close()
			sr.watcher = nil
		}
	}
	_ = e.saveStateLocked()
	e.mu.Unlock()

	// Persist any accumulated live watcher delta overlay cleanly before shutting down.
	if e.hasPendingDelta() {
		_ = e.compactDeltaToBase()
	}

	e.cancel()
	e.wg.Wait()

	// Cancel any lingering readers and release mappings.
	e.snapMu.Lock()
	if e.oldSnap != nil {
		e.oldSnap.CancelActiveReaders()
		e.oldSnap.Retire()
		e.oldSnap = nil
	}
	if e.currentSnap != nil {
		e.currentSnap.CancelActiveReaders()
		e.currentSnap.Retire()
		e.currentSnap = nil
	}
	e.snapMu.Unlock()

	e.nameQueryCache.Clear()
	e.snippetCache.Clear()

	if e.extractor != nil {
		_ = e.extractor.Close()
	}
	var err error
	if e.indexLock != nil {
		err = e.indexLock.Release()
		e.indexLock = nil
	}
	return err
}

// InstanceID returns the unique running instance ID.
func (e *Engine) InstanceID() string { return e.instanceID }

// OwnerMode returns whether this engine is owned by GUI or standalone daemon.
func (e *Engine) OwnerMode() model.OwnerMode { return e.ownerMode }

// StartedAt returns the UTC start timestamp.
func (e *Engine) StartedAt() time.Time { return e.startedAt }

// EventSeq returns the latest broadcast event sequence number.
func (e *Engine) EventSeq() uint64 {
	e.evMu.Lock()
	defer e.evMu.Unlock()
	return e.eventSeq
}

// Subscribe registers a bounded subscriber channel and reports whether events since lastSeq were dropped.
func (e *Engine) Subscribe(lastSeq uint64) (subID string, ch <-chan EngineEvent, curSeq uint64, resyncRequired bool) {
	e.evMu.Lock()
	defer e.evMu.Unlock()
	e.nextSubID++
	subID = fmt.Sprintf("sub_%d", e.nextSubID)
	c := make(chan EngineEvent, 64)
	e.subscribers[subID] = c
	curSeq = e.eventSeq
	if lastSeq > 0 && lastSeq < curSeq {
		if len(e.eventHistory) == 0 || lastSeq < e.eventHistory[0].Seq-1 {
			resyncRequired = true
		} else {
			for _, ev := range e.eventHistory {
				if ev.Seq > lastSeq {
					select {
					case c <- ev:
					default:
						resyncRequired = true
					}
				}
			}
		}
	}
	return subID, c, curSeq, resyncRequired
}

// Unsubscribe removes a subscriber channel.
func (e *Engine) Unsubscribe(subID string) bool {
	e.evMu.Lock()
	defer e.evMu.Unlock()
	if ch, ok := e.subscribers[subID]; ok {
		delete(e.subscribers, subID)
		close(ch)
		return true
	}
	return false
}

func (e *Engine) publishEvent(topic string, payload any) {
	e.evMu.Lock()
	e.eventSeq++
	ev := EngineEvent{Seq: e.eventSeq, Topic: topic, Payload: payload}
	e.eventHistory = append(e.eventHistory, ev)
	if len(e.eventHistory) > maxEventHistory {
		e.eventHistory = e.eventHistory[len(e.eventHistory)-maxEventHistory:]
	}
	for _, ch := range e.subscribers {
		select {
		case ch <- ev:
		default:
			// Slow subscriber: drop so engine never blocks; client detects seq gap and resyncs (Spec §13.1, §13.4).
		}
	}
	e.evMu.Unlock()
}

func (e *Engine) recordError(code model.ErrorCode) {
	if code == "" {
		return
	}
	e.errMu.Lock()
	e.errorCounts[code]++
	e.errMu.Unlock()
}

// Capabilities builds the live EngineCapabilities advertised during IPC hello and diagnostics (Spec §12.1, TXT-002).
func (e *Engine) Capabilities() model.EngineCapabilities {
	e.mu.RLock()
	contentEnabled := false
	for _, sr := range e.sources {
		if sr.source.ContentPolicy.Enabled {
			contentEnabled = true
			break
		}
	}
	limits := e.limits
	e.mu.RUnlock()

	var formats []model.FormatCapability
	var encodings []string
	if e.extractor != nil {
		formats = e.extractor.SupportedFormats()
		encodings = e.extractor.SupportedEncodings()
	}

	ntfsInfo := e.probeNTFSHelperInfo()
	return model.EngineCapabilities{
		OwnerMode:                 e.ownerMode,
		Platform:                  runtime.GOOS,
		Arch:                      runtime.GOARCH,
		SupportedScopes:           []model.SearchScope{model.ScopeAll, model.ScopeFiles, model.ScopeContent},
		SupportedFilters:          []string{"type", "ext", "kind", "in", "size", "modified"},
		SupportedSorts:            []model.SortOrder{model.SortRelevance, model.SortNameAsc, model.SortNameDesc, model.SortModifiedDesc, model.SortModifiedAsc, model.SortSizeDesc, model.SortSizeAsc},
		SupportedFormats:          formats,
		SupportedEncodings:        encodings,
		NTFSAccelerationAvailable: ntfsInfo.Available,
		NTFSHelper:                ntfsInfo,
		WatcherBackend:            platform.WatcherBackendName(),
		ContentSearchEnabled:      contentEnabled,
		ResourceLimits:            limits,
	}
}

// DiagnosticsSummary returns sanitized process, cache, source, and error diagnostics (Spec §17.3).
func (e *Engine) DiagnosticsSummary(includeUnsanitized bool) model.DiagnosticsSummary {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	pstats := platform.ProcessMemoryStats()

	e.mu.RLock()
	statuses := e.statusesLocked("")
	totalWatches := 0
	for _, sr := range e.sources {
		if sr.watcher != nil {
			totalWatches += sr.watcher.WatchCount()
		}
	}
	e.mu.RUnlock()

	e.errMu.Lock()
	errCopy := make(map[model.ErrorCode]int, len(e.errorCounts))
	for k, v := range e.errorCounts {
		errCopy[k] = v
	}
	e.errMu.Unlock()

	activeWorkers := 0
	if e.extractor != nil {
		activeWorkers = e.extractor.ActiveWorkers()
	}

	caps := e.Capabilities()
	return model.DiagnosticsSummary{
		Version:    model.CurrentVersionInfo(),
		InstanceID: e.instanceID,
		OwnerMode:  e.ownerMode,
		UptimeSec:  int64(time.Since(e.startedAt).Seconds()),
		Capabilities: model.Capability{
			Engine: &caps,
		},
		Sources: statuses,
		Memory: model.ResourceUsage{
			GoHeapBytes:        ms.HeapAlloc,
			GoSysBytes:         ms.Sys,
			PrivateBytes:       pstats.PrivateBytes,
			WorkingSetBytes:    pstats.WorkingSetBytes,
			PSSBytes:           pstats.PSSBytes,
			FilenameCacheBytes: e.nameQueryCache.BytesUsed(),
			ContentCacheBytes:  e.snippetCache.BytesUsed(),
			IndexDiskBytes:     e.indexDisk.Load(),
			ActiveWorkers:      activeWorkers,
			OpenHandles:        pstats.OpenHandles,
			WatchCount:         totalWatches,
		},
		RecentErrorCounts: errCopy,
		Sanitized:         !includeUnsanitized,
	}
}

// ListSources returns all configured sources, statuses, and global exclusion policies.
func (e *Engine) ListSources() protocol.SourcesListResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	sources := make([]model.Source, 0, len(e.sources))
	for _, sr := range e.sources {
		sources = append(sources, sr.source)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].SourceID < sources[j].SourceID })
	return protocol.SourcesListResult{
		Sources:                   sources,
		Statuses:                  e.statusesLocked(""),
		GlobalNameExcludeGlobs:    append([]string(nil), e.globalNameExcludeGlobs...),
		GlobalContentExcludeGlobs: append([]string(nil), e.globalContentExcludeGlobs...),
	}
}

// IndexStatus returns statuses for one source or all sources (when sourceID == "").
// Performs a lightweight throttled NTFS helper probe so newly-started privileged helpers
// immediately auto-upgrade eligible existing sources without restarting deziromenud (v0.1.3).
func (e *Engine) IndexStatus(sourceID string) protocol.IndexStatusResult {
	if e.ntfsClient != nil {
		_ = e.probeNTFSHelper(e.ctx, false)
	}
	e.mu.RLock()
	statuses := e.statusesLocked(sourceID)
	e.mu.RUnlock()
	return protocol.IndexStatusResult{
		Statuses: statuses,
		EventSeq: e.EventSeq(),
	}
}

func (e *Engine) statusesLocked(sourceID string) []model.IndexStatus {
	out := make([]model.IndexStatus, 0, len(e.sources))
	for id, sr := range e.sources {
		if sourceID != "" && id != sourceID {
			continue
		}
		st := sr.status
		if sr.watcher != nil {
			st.WatchCount = sr.watcher.WatchCount()
			st.WatchLimit = sr.watcher.WatchLimit()
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourceID < out[j].SourceID })
	return out
}

// AddSource registers a new logical search root with a fresh incarnation and kicks off watch-before-scan indexing.
func (e *Engine) AddSource(params protocol.SourcesAddParams) (protocol.SourcesAddResult, error) {
	if strings.TrimSpace(params.NativeRoot) == "" {
		return protocol.SourcesAddResult{}, model.NewError(model.ErrInvalidQuery, "native_root is required")
	}
	normRoot := platform.NormalizeRootPath(params.NativeRoot)
	if platform.IsVirtualOrExcludedMount(normRoot) {
		return protocol.SourcesAddResult{}, model.NewError(model.ErrPermissionDenied, fmt.Sprintf("virtual filesystem %q cannot be indexed", normRoot))
	}

	fsID, probeErr := platform.ProbeFilesystem(normRoot)
	initialState := model.SourceStateScanning
	var errCode model.ErrorCode
	var reason string
	if probeErr != nil {
		if os.IsNotExist(probeErr) {
			initialState = model.SourceStateOffline
			errCode = model.ErrSourceOffline
			reason = "source directory is currently unavailable"
		} else if os.IsPermission(probeErr) {
			initialState = model.SourceStatePermissionDenied
			errCode = model.ErrPermissionDenied
			reason = probeErr.Error()
		} else {
			initialState = model.SourceStateError
			errCode = model.ErrInternal
			reason = probeErr.Error()
		}
		fsID.CaseSensitive = platform.DefaultCaseSensitive()
	}

	mode := params.Mode
	if mode == "" {
		mode = model.SourceModeDirectoryWalk
	}
	// Apply safe default content policy bounds while strictly keeping IncludeGitWorktrees=false (TXT-001).
	cp := sanitizeContentPolicy(params.ContentPolicy, e.limits)
	np := params.NamePolicy
	// Populate visible, user-editable default volatile OS/cache exclusions when indexing a whole Windows drive root (v0.1.2).
	if len(np.ExcludePaths) == 0 && len(np.ExcludeGlobs) == 0 && platform.IsDriveRoot(normRoot) {
		np.ExcludePaths, np.ExcludeGlobs = platform.DefaultDriveExclusions(normRoot)
	}

	// Probe live NTFS helper OUTSIDE e.mu.Lock() so pipe I/O never stalls engine mutex.
	effectiveMode, fallbackReason := e.resolveEffectiveSourceModeLive(e.ctx, model.Source{
		NativeRoot:         normRoot,
		FilesystemIdentity: fsID,
		Mode:               mode,
	}, true)

	e.mu.Lock()
	existingList := e.sourceSliceLocked()
	e.nextIncarnation++
	inc := e.nextIncarnation
	e.policyRevision++
	polRev := e.policyRevision

	src := model.Source{
		SourceID:           "src_" + uuid.NewString()[:8],
		Incarnation:        inc,
		DisplayName:        params.DisplayName,
		NativeRoot:         normRoot,
		NativeRootBytes:    params.NativeRootBytes,
		FilesystemIdentity: fsID,
		Mode:               mode,
		PolicyRevision:     polRev,
		ContentEpoch:       e.contentEpoch,
		NamePolicy:         np,
		ContentPolicy:      cp,
		CreatedAt:          time.Now().UTC(),
		UpdatedAt:          time.Now().UTC(),
	}
	if src.DisplayName == "" {
		src.DisplayName = filepath.Base(normRoot)
	}
	if err := DetectContentProfileConflict(src, existingList); err != nil {
		e.mu.Unlock()
		return protocol.SourcesAddResult{}, err
	}

	st := model.IndexStatus{
		SourceID:       src.SourceID,
		Incarnation:    src.Incarnation,
		State:          initialState,
		Mode:           effectiveMode,
		RequestedMode:  src.Mode,
		FallbackReason: fallbackReason,
		Generation:     e.generation,
		PolicyRevision: polRev,
		ContentEpoch:   e.contentEpoch,
		Coverage: model.Coverage{
			Complete: false,
			State:    model.CoverageBuilding,
			Building: initialState == model.SourceStateScanning,
		},
		Reason:    reason,
		ErrorCode: errCode,
	}
	sr := &sourceRuntime{
		source:        src,
		status:        st,
		dirtySubtrees: make(map[string]struct{}),
		dirtyPaths:    make(map[string]struct{}),
	}
	e.sources[src.SourceID] = sr
	if err := e.saveStateLocked(); err != nil {
		delete(e.sources, src.SourceID)
		e.mu.Unlock()
		return protocol.SourcesAddResult{}, model.NewError(model.ErrInternal, fmt.Sprintf("failed to persist source state: %v", err))
	}
	e.mu.Unlock()

	e.nameQueryCache.Clear()
	e.publishEvent(protocol.EventSourceChanged, src)
	e.publishEvent(protocol.EventIndexStatus, st)

	jobID := ""
	if initialState == model.SourceStateScanning {
		jobID = "job_" + uuid.NewString()[:8]
		e.startWatcherForSource(src.SourceID)
		e.inFlightScans.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.inFlightScans.Add(-1)
			e.scanAndReconcileSource(src.SourceID, src.Incarnation, jobID, false)
		}()
	}

	return protocol.SourcesAddResult{
		Source: src,
		Status: st,
		JobID:  jobID,
	}, nil
}

// UpdateSource modifies an existing source's policies, bumps policy_revision, and immediately enforces revocations (TXT-005).
// When Mode switches to ntfs_accelerated or auto, probes the NTFS helper pipe LIVE outside e.mu
// and immediately switches effective mode + triggers a fresh NTFS-accelerated scan/checkpoint (v0.1.3).
func (e *Engine) UpdateSource(params protocol.SourcesUpdateParams) (protocol.SourcesUpdateResult, error) {
	// Snapshot candidate source for live NTFS helper probe OUTSIDE e.mu.Lock().
	e.mu.RLock()
	origSR, ok := e.sources[params.SourceID]
	if !ok {
		e.mu.RUnlock()
		return protocol.SourcesUpdateResult{}, model.NewError(model.ErrNotFound, fmt.Sprintf("source %q not found", params.SourceID))
	}
	probeCandidate := origSR.source
	if params.Mode != nil {
		probeCandidate.Mode = *params.Mode
	}
	e.mu.RUnlock()

	forceProbe := params.Mode != nil && (*params.Mode == model.SourceModeNTFSAccelerated || *params.Mode == model.SourceModeAuto)
	effMode, fbReason := e.resolveEffectiveSourceModeLive(e.ctx, probeCandidate, forceProbe)

	e.mu.Lock()
	sr, ok := e.sources[params.SourceID]
	if !ok {
		e.mu.Unlock()
		return protocol.SourcesUpdateResult{}, model.NewError(model.ErrNotFound, fmt.Sprintf("source %q not found", params.SourceID))
	}

	prevEffMode := sr.status.Mode
	updated := sr.source
	if params.DisplayName != nil {
		updated.DisplayName = *params.DisplayName
	}
	if params.Mode != nil {
		updated.Mode = *params.Mode
		// Explicit user mode switch clears any prior automatic-upgrade fallback cooldown.
		sr.ntfsFallbackAt = time.Time{}
	}
	if params.NamePolicy != nil {
		updated.NamePolicy = *params.NamePolicy
	}
	contentToggledOff := false
	if params.ContentPolicy != nil {
		prevEnabled := updated.ContentPolicy.Enabled
		updated.ContentPolicy = sanitizeContentPolicy(*params.ContentPolicy, e.limits)
		if prevEnabled && !updated.ContentPolicy.Enabled {
			contentToggledOff = true
		}
	}

	if err := DetectContentProfileConflict(updated, e.sourceSliceLocked()); err != nil {
		e.mu.Unlock()
		return protocol.SourcesUpdateResult{}, err
	}

	e.policyRevision++
	updated.PolicyRevision = e.policyRevision
	updated.UpdatedAt = time.Now().UTC()
	sr.source = updated
	sr.status.PolicyRevision = e.policyRevision
	sr.status.Mode = effMode
	sr.status.RequestedMode = updated.Mode
	sr.status.FallbackReason = fbReason
	if effMode != prevEffMode {
		sr.ntfsCheckpoint = nil
		// Immediately cancel any slow in-flight ordinary walk before starting the new mode scan (v0.1.4).
		if sr.scanCancel != nil {
			sr.scanCancel()
		}
		if sr.status.State != model.SourceStatePaused && sr.status.State != model.SourceStateOffline {
			sr.status.State = model.SourceStateScanning
			sr.status.Reason = ""
		}
	}

	if err := e.saveStateLocked(); err != nil {
		e.mu.Unlock()
		return protocol.SourcesUpdateResult{}, model.NewError(model.ErrInternal, fmt.Sprintf("persist source update: %v", err))
	}

	anyContentEnabled := false
	for _, s := range e.sources {
		if s.source.ContentPolicy.Enabled {
			anyContentEnabled = true
			break
		}
	}
	st := sr.status
	e.mu.Unlock()

	// Immediately prune excluded entries/content and invalidate caches (Spec TXT-005, AC-IDX-06, AC-TXT-10).
	e.recomputeMembershipsAndPrune()
	e.nameQueryCache.Clear()
	e.snippetCache.Clear()

	// If all content indexing is now disabled, stop workers and release content caches (Spec §15.2, AC-MEM-03).
	if contentToggledOff && !anyContentEnabled {
		e.clearContentQueue()
		e.snippetCache.Clear()
		if e.extractor != nil {
			_ = e.extractor.Close()
		}
	}

	jobID := "job_" + uuid.NewString()[:8]
	e.inFlightScans.Add(1)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer e.inFlightScans.Add(-1)
		e.scanAndReconcileSource(updated.SourceID, updated.Incarnation, jobID, false)
	}()

	e.publishEvent(protocol.EventSourceChanged, updated)
	e.publishEvent(protocol.EventIndexStatus, st)
	return protocol.SourcesUpdateResult{
		Source: updated,
		Status: st,
		JobID:  jobID,
	}, nil
}

// RemoveSource removes a logical source WITHOUT deleting any user files, keeping physical entries still
// covered by any other overlapping source (Spec IDX-001, §14.3, AC-IDX-06, AC-SEC-04).
func (e *Engine) RemoveSource(sourceID string) (protocol.SourcesRemoveResult, error) {
	e.mu.Lock()
	sr, ok := e.sources[sourceID]
	if !ok {
		e.mu.Unlock()
		return protocol.SourcesRemoveResult{}, model.NewError(model.ErrNotFound, fmt.Sprintf("source %q not found", sourceID))
	}
	if sr.watchCancel != nil {
		sr.watchCancel()
	}
	if sr.scanCancel != nil {
		sr.scanCancel()
	}
	if sr.watcher != nil {
		_ = sr.watcher.Close()
		sr.watcher = nil
	}
	delete(e.sources, sourceID)
	e.policyRevision++
	polRev := e.policyRevision
	// Persist revocation BEFORE cleanup so crash/re-add cannot resurrect data (Spec TXT-005, AC-TXT-10).
	if err := e.saveStateLocked(); err != nil {
		e.mu.Unlock()
		return protocol.SourcesRemoveResult{}, model.NewError(model.ErrInternal, fmt.Sprintf("persist source removal: %v", err))
	}
	e.mu.Unlock()

	e.dropQueuedTasksForSource(sourceID)
	e.recomputeMembershipsAndPrune()
	e.nameQueryCache.Clear()
	e.snippetCache.Clear()
	_ = e.publishSnapshot()

	e.publishEvent(protocol.EventSourceChanged, map[string]any{"source_id": sourceID, "removed": true, "policy_revision": polRev})
	return protocol.SourcesRemoveResult{
		Removed:        true,
		PolicyRevision: polRev,
	}, nil
}

// PauseIndex pauses indexing/watcher updates for one or all sources without accumulating unbounded events (Spec IDX-002).
func (e *Engine) PauseIndex(sourceID string) protocol.IndexControlResult {
	e.mu.Lock()
	for id, sr := range e.sources {
		if sourceID != "" && id != sourceID {
			continue
		}
		if sr.status.State != model.SourceStateOffline && sr.status.State != model.SourceStatePermissionDenied {
			if sr.scanCancel != nil {
				sr.scanCancel()
			}
			sr.status.State = model.SourceStatePaused
			sr.status.Reason = "indexing paused by user"
		}
	}
	statuses := e.statusesLocked(sourceID)
	e.mu.Unlock()
	for _, st := range statuses {
		e.publishEvent(protocol.EventIndexStatus, st)
	}
	return protocol.IndexControlResult{Statuses: statuses}
}

// ResumeIndex resumes paused sources and reconciles any dirty changes accumulated while paused (Spec IDX-002, AC-IDX-05).
func (e *Engine) ResumeIndex(sourceID string) protocol.IndexControlResult {
	type resumeTarget struct {
		id  string
		inc uint64
	}
	var targets []resumeTarget
	e.mu.Lock()
	for id, sr := range e.sources {
		if sourceID != "" && id != sourceID {
			continue
		}
		if sr.status.State == model.SourceStatePaused {
			if sr.pausedDirty || sr.dirtyFull || sr.overflowPending || len(sr.dirtyPaths) > 0 || len(sr.dirtySubtrees) > 0 {
				sr.status.State = model.SourceStateCatchingUp
				sr.status.Reason = "reconciling changes accumulated while paused"
				targets = append(targets, resumeTarget{id: id, inc: sr.source.Incarnation})
			} else {
				sr.status.State = model.SourceStateReady
				sr.status.Reason = ""
			}
			sr.pausedDirty = false
			sr.pausedEvents = 0
		}
	}
	statuses := e.statusesLocked(sourceID)
	e.mu.Unlock()

	jobID := ""
	if len(targets) > 0 {
		jobID = "job_" + uuid.NewString()[:8]
		for _, t := range targets {
			t := t
			e.inFlightScans.Add(1)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer e.inFlightScans.Add(-1)
				e.scanAndReconcileSource(t.id, t.inc, jobID, false)
			}()
		}
	}
	for _, st := range statuses {
		e.publishEvent(protocol.EventIndexStatus, st)
	}
	return protocol.IndexControlResult{JobID: jobID, Statuses: statuses}
}

// RebuildIndex triggers a background rebuild of filename, content, or all index data while old generation keeps serving (Spec IDX-003).
func (e *Engine) RebuildIndex(sourceID, scope string) protocol.IndexControlResult {
	if scope == "" {
		scope = "all"
	}
	type target struct {
		id  string
		inc uint64
	}
	var targets []target
	e.mu.Lock()
	for id, sr := range e.sources {
		if sourceID != "" && id != sourceID {
			continue
		}
		sr.status.State = model.SourceStateRebuilding
		sr.status.Reason = "rebuilding " + scope + " index"
		sr.status.ErrorCode = ""
		targets = append(targets, target{id: id, inc: sr.source.Incarnation})
	}
	if scope == "content" || scope == "all" {
		e.contentEpoch++
		for _, sr := range e.sources {
			if sourceID == "" || sr.source.SourceID == sourceID {
				sr.source.ContentEpoch = e.contentEpoch
				sr.status.ContentEpoch = e.contentEpoch
			}
		}
		_ = e.saveStateLocked()
	}
	statuses := e.statusesLocked(sourceID)
	e.mu.Unlock()

	jobID := "job_" + uuid.NewString()[:8]
	for _, t := range targets {
		t := t
		e.inFlightScans.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.inFlightScans.Add(-1)
			e.scanAndReconcileSource(t.id, t.inc, jobID, scope == "content")
		}()
	}
	return protocol.IndexControlResult{JobID: jobID, Statuses: statuses}
}

// ConfigureContent updates per-source or global content settings and enforces revision/epoch fencing (Spec TXT-001..005).
func (e *Engine) ConfigureContent(params protocol.ContentConfigureParams) (protocol.ContentConfigureResult, error) {
	e.mu.Lock()
	e.policyRevision++
	if params.GlobalContentExcludeGlobs != nil {
		e.globalContentExcludeGlobs = append([]string(nil), params.GlobalContentExcludeGlobs...)
	}
	if params.ContentDiskBudgetBytes != nil && *params.ContentDiskBudgetBytes > 0 {
		e.limits.ContentDiskBudgetBytes = *params.ContentDiskBudgetBytes
	}
	if params.MaxExtractWorkers != nil && *params.MaxExtractWorkers >= 1 && *params.MaxExtractWorkers <= 2 {
		e.limits.MaxExtractWorkers = *params.MaxExtractWorkers
	}

	var updatedSources []model.Source
	var updatedStatuses []model.IndexStatus
	if params.SourceID != "" {
		sr, ok := e.sources[params.SourceID]
		if !ok {
			e.mu.Unlock()
			return protocol.ContentConfigureResult{}, model.NewError(model.ErrNotFound, fmt.Sprintf("source %q not found", params.SourceID))
		}
		if params.ContentPolicy != nil {
			cand := sr.source
			cand.ContentPolicy = sanitizeContentPolicy(*params.ContentPolicy, e.limits)
			if err := DetectContentProfileConflict(cand, e.sourceSliceLocked()); err != nil {
				e.mu.Unlock()
				return protocol.ContentConfigureResult{}, err
			}
			cand.PolicyRevision = e.policyRevision
			cand.UpdatedAt = time.Now().UTC()
			sr.source = cand
			sr.status.PolicyRevision = e.policyRevision
			updatedSources = append(updatedSources, cand)
			updatedStatuses = append(updatedStatuses, sr.status)
		}
	} else if params.ContentPolicy != nil && len(e.sources) > 0 {
		// Global ContentPolicy update (SourceID == ""): apply cleanly to matching sources so
		// global settings toggles/format/size controls never silently no-op (v0.1.3).
		sanitized := sanitizeContentPolicy(*params.ContentPolicy, e.limits)
		var targetIDs []string
		if len(sanitized.IncludePaths) > 0 {
			for id, sr := range e.sources {
				cs := sr.source.FilesystemIdentity.CaseSensitive
				for _, inc := range sanitized.IncludePaths {
					if platform.PathUnderRoot(inc, sr.source.NativeRoot, cs) || platform.PathUnderRoot(sr.source.NativeRoot, inc, cs) {
						targetIDs = append(targetIDs, id)
						break
					}
				}
			}
		}
		if len(targetIDs) == 0 {
			for id, sr := range e.sources {
				if sr.source.ContentPolicy.Enabled {
					targetIDs = append(targetIDs, id)
				}
			}
		}
		if len(targetIDs) == 0 {
			for id := range e.sources {
				targetIDs = append(targetIDs, id)
			}
		}
		sort.Strings(targetIDs)
		for _, id := range targetIDs {
			sr := e.sources[id]
			cand := sr.source
			cand.ContentPolicy = sanitized
			if err := DetectContentProfileConflict(cand, e.sourceSliceLocked()); err != nil {
				e.mu.Unlock()
				return protocol.ContentConfigureResult{}, err
			}
			cand.PolicyRevision = e.policyRevision
			cand.UpdatedAt = time.Now().UTC()
			sr.source = cand
			sr.status.PolicyRevision = e.policyRevision
			updatedSources = append(updatedSources, cand)
			updatedStatuses = append(updatedStatuses, sr.status)
		}
	}

	if err := e.saveStateLocked(); err != nil {
		e.mu.Unlock()
		return protocol.ContentConfigureResult{}, model.NewError(model.ErrInternal, fmt.Sprintf("persist content config: %v", err))
	}
	polRev := e.policyRevision
	ce := e.contentEpoch
	anyContent := false
	for _, sr := range e.sources {
		if sr.source.ContentPolicy.Enabled {
			anyContent = true
			break
		}
	}
	e.mu.Unlock()

	contentPruned := e.recomputeContentPrune()
	e.snippetCache.Clear()
	if !anyContent {
		e.clearContentQueue()
		if e.extractor != nil {
			_ = e.extractor.Close()
		}
	}
	if contentPruned {
		// Publish content-only snapshot (namesMutated=false: zero DZN2 rewrite, preserves delta overlay!).
		_ = e.publishSnapshot()
	}

	jobID := ""
	for _, us := range updatedSources {
		if us.ContentPolicy.Enabled {
			if jobID == "" {
				jobID = "job_" + uuid.NewString()[:8]
			}
			srcCopy := us
			e.inFlightScans.Add(1)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer e.inFlightScans.Add(-1)
				e.scanAndReconcileSource(srcCopy.SourceID, srcCopy.Incarnation, jobID, true)
			}()
		}
	}

	// Refresh latest statuses after prune and broadcast live source/status updates.
	e.mu.RLock()
	latestStatuses := make([]model.IndexStatus, 0, len(updatedSources))
	for _, us := range updatedSources {
		if sr, ok := e.sources[us.SourceID]; ok {
			latestStatuses = append(latestStatuses, sr.status)
		}
	}
	if len(latestStatuses) == 0 {
		latestStatuses = updatedStatuses
	}
	e.mu.RUnlock()

	for _, us := range updatedSources {
		e.publishEvent(protocol.EventSourceChanged, us)
	}
	for _, st := range latestStatuses {
		e.publishEvent(protocol.EventIndexStatus, st)
	}

	var primarySrc *model.Source
	if len(updatedSources) > 0 {
		cp := updatedSources[0]
		primarySrc = &cp
	}
	return protocol.ContentConfigureResult{
		Source:         primarySrc,
		PolicyRevision: polRev,
		ContentEpoch:   ce,
		JobID:          jobID,
	}, nil
}

// ClearContent increments content_epoch and deletes indexed content records without touching user files or filename index (Spec TXT-005, §14.3, AC-TXT-10).
func (e *Engine) ClearContent(sourceID string) (protocol.ContentClearResult, error) {
	e.mu.Lock()
	e.contentEpoch++
	ce := e.contentEpoch
	e.policyRevision++
	for id, sr := range e.sources {
		if sourceID != "" && id != sourceID {
			continue
		}
		sr.source.ContentEpoch = ce
		sr.status.ContentEpoch = ce
		sr.status.Counts.Extracted = 0
		sr.status.Counts.PendingExtract = 0
		sr.status.Counts.Truncated = 0
		sr.status.Counts.StaleContent = 0
	}
	// Persist new content_epoch FIRST so in-flight workers cannot commit old documents (TXT-005).
	if err := e.saveStateLocked(); err != nil {
		e.mu.Unlock()
		return protocol.ContentClearResult{}, model.NewError(model.ErrInternal, fmt.Sprintf("persist content clear: %v", err))
	}
	if sourceID == "" {
		e.contentDocs = make(map[string]*model.ContentDocument)
		e.contentTexts = make(map[string]string)
		e.contentBytes = 0
		e.contentDirty = true
	} else {
		for entryID, doc := range e.contentDocs {
			belongsOnly := true
			for _, m := range doc.FileRef.SourceMemberships {
				if m != sourceID {
					belongsOnly = false
					break
				}
			}
			if belongsOnly || len(doc.FileRef.SourceMemberships) == 0 {
				delete(e.contentDocs, entryID)
				if txt, ok := e.contentTexts[entryID]; ok {
					e.contentBytes -= int64(len(txt))
					delete(e.contentTexts, entryID)
				}
				e.contentDirty = true
			}
		}
	}
	e.mu.Unlock()

	if sourceID == "" {
		e.clearContentQueue()
	} else {
		e.dropQueuedTasksForSource(sourceID)
	}
	e.snippetCache.Clear()
	_ = e.publishSnapshot()

	return protocol.ContentClearResult{
		ContentEpoch: ce,
	}, nil
}

// WaitIdle waits until all in-flight scans, snapshot publishes, and queued content extractions complete.
func (e *Engine) WaitIdle(ctx context.Context) error {
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		e.taskMu.Lock()
		pending := len(e.taskOrder)
		busy := e.contentBusy || e.contentDirtyPublish
		e.taskMu.Unlock()

		if pending == 0 && !busy && e.inFlightScans.Load() == 0 {
			e.mu.RLock()
			scanning := false
			for _, sr := range e.sources {
				if sr.status.State == model.SourceStateScanning || sr.status.State == model.SourceStateRebuilding || sr.status.State == model.SourceStateCatchingUp {
					scanning = true
					break
				}
			}
			e.mu.RUnlock()
			if !scanning {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func sanitizeContentPolicy(cp model.ContentPolicy, limits model.ResourceLimits) model.ContentPolicy {
	// Never inherit upstream auto Git worktree expansion unless explicitly enabled (Spec TXT-001, AC-TXT-04).
	if cp.MaxPlainRawBytes <= 0 {
		cp.MaxPlainRawBytes = limits.MaxPlainRawBytes
	}
	if cp.MaxPlainTextBytes <= 0 {
		cp.MaxPlainTextBytes = limits.MaxPlainTextBytes
	}
	if cp.MaxContainerRawBytes <= 0 {
		cp.MaxContainerRawBytes = limits.MaxContainerRawBytes
	}
	if cp.MaxContainerTextBytes <= 0 {
		cp.MaxContainerTextBytes = limits.MaxContainerTextBytes
	}
	if len(cp.FormatGroups) == 0 {
		cp.FormatGroups = []string{"text", "html", "pdf", "ooxml"}
	}
	// Clean explicit include paths without mutating case.
	if len(cp.IncludePaths) > 0 {
		cleaned := make([]string, 0, len(cp.IncludePaths))
		for _, p := range cp.IncludePaths {
			if strings.TrimSpace(p) != "" {
				cleaned = append(cleaned, platform.NormalizeRootPath(p))
			}
		}
		cp.IncludePaths = cleaned
	}
	return cp
}

func (e *Engine) sourceSliceLocked() []model.Source {
	out := make([]model.Source, 0, len(e.sources))
	for _, sr := range e.sources {
		out = append(out, sr.source)
	}
	return out
}

func (e *Engine) startExistingSources() {
	type item struct {
		id           string
		inc          uint64
		hasDiskCache bool
		hasNTFSCP    bool
		isDriveRoot  bool
		cachedCount  int64
	}
	var list []item
	e.mu.RLock()
	for id, sr := range e.sources {
		if sr.status.State != model.SourceStatePaused && sr.status.State != model.SourceStateCorrupt {
			list = append(list, item{
				id:           id,
				inc:          sr.source.Incarnation,
				hasDiskCache: sr.hasDiskCache,
				hasNTFSCP:    sr.ntfsCheckpoint != nil,
				isDriveRoot:  platform.IsDriveRoot(sr.source.NativeRoot),
				cachedCount:  sr.status.Counts.Indexed,
			})
		}
	}
	e.mu.RUnlock()

	for _, it := range list {
		e.startWatcherForSource(it.id)
		it := it

		// v0.1.6 Disk Cache Startup: when a valid DZN2 shard is already cached on disk,
		// serve it IMMEDIATELY in SourceStateReady instead of forcing a full rescan on every restart!
		if it.hasDiskCache {
			// 1. If NTFS helper is online and a persisted USN checkpoint exists: catch up ONLY offline
			//    changes via incremental PollNTFSJournal (FSCTL_READ_USN_JOURNAL), ZERO full MFT EnumRoot!
			if it.hasNTFSCP && e.ntfsClient != nil {
				e.inFlightScans.Add(1)
				e.wg.Add(1)
				go func() {
					defer e.wg.Done()
					defer e.inFlightScans.Add(-1)
					st := e.probeNTFSHelper(e.ctx, true)
					if st.Available {
						_ = e.PollNTFSJournal(e.ctx, it.id)
					}
				}()
				continue
			}
			// 2. For drive roots (C:\, D:\) or cached trees >= 256 entries: ZERO startup walk!
			//    The mmap'd DZN2 shard is already live and the filesystem watcher tracks all new changes.
			if it.isDriveRoot || it.cachedCount >= startupSmallReconcileMaxEntries {
				continue
			}
			// 3. For tiny non-drive-root dirs (< 256 entries, e.g. AC-IDX-04 tests): run a fast
			//    non-destructive delta-only diff that does ZERO shard writes when nothing changed!
			e.inFlightScans.Add(1)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer e.inFlightScans.Add(-1)
				e.reconcileSmallCachedSourceDelta(it.id, it.inc)
			}()
			continue
		}

		// Missing shard / newly-added source / legacy v1 upgrade: run initial full scan.
		e.inFlightScans.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.inFlightScans.Add(-1)
			e.scanAndReconcileSource(it.id, it.inc, "startup_"+it.id, false)
		}()
	}
}

func (e *Engine) startWatcherForSource(sourceID string) {
	if e.disableWatch {
		return
	}
	e.mu.Lock()
	sr, ok := e.sources[sourceID]
	if !ok {
		e.mu.Unlock()
		return
	}
	if sr.watcher != nil {
		e.mu.Unlock()
		return
	}
	root := sr.source.NativeRoot
	crossMount := sr.source.NamePolicy.CrossMountPoints
	excludes := append([]string(nil), e.protectedPaths...)
	excludes = append(excludes, sr.source.NamePolicy.ExcludePaths...)
	excludeGlobs := append([]string(nil), sr.source.NamePolicy.ExcludeGlobs...)
	excludeGlobs = append(excludeGlobs, e.globalNameExcludeGlobs...)
	inc := sr.source.Incarnation
	e.mu.Unlock()

	w, err := platform.NewWatcher(platform.WatcherOptions{
		Root:             root,
		ExcludePaths:     excludes,
		ExcludeGlobs:     excludeGlobs,
		CrossMountPoints: crossMount,
	})
	if err != nil {
		e.mu.Lock()
		if cur, ok := e.sources[sourceID]; ok && cur.source.Incarnation == inc {
			if errors.Is(err, platform.ErrWatchLimit) {
				cur.status.State = model.SourceStateDegraded
				cur.status.Reason = "filesystem watcher limit reached; operating in degraded mode"
			} else if os.IsPermission(err) {
				cur.status.State = model.SourceStatePermissionDenied
				cur.status.ErrorCode = model.ErrPermissionDenied
				cur.status.Reason = err.Error()
			}
		}
		e.mu.Unlock()
		return
	}

	wctx, wcancel := context.WithCancel(e.ctx)
	e.mu.Lock()
	sr, ok = e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		e.mu.Unlock()
		wcancel()
		_ = w.Close()
		return
	}
	sr.watcher = w
	sr.watchCancel = wcancel
	e.mu.Unlock()

	flushCh := make(chan struct{}, 1)
	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		e.watchLoop(wctx, sourceID, inc, w, flushCh)
	}()
	go func() {
		defer e.wg.Done()
		e.watchFlushLoop(wctx, sourceID, inc, flushCh)
	}()
}

func (e *Engine) watchLoop(ctx context.Context, sourceID string, inc uint64, w platform.Watcher, flushCh chan<- struct{}) {
	timer := time.NewTimer(e.debounceWindow)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()
	timerArmed := false

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events():
			if !ok {
				return
			}
			e.handleWatchEvent(sourceID, inc, ev)
			if !timerArmed {
				timer.Reset(e.debounceWindow)
				timerArmed = true
			}
		case <-timer.C:
			timerArmed = false
			// Non-blocking handoff to watchFlushLoop so watchLoop NEVER stalls draining OS events!
			select {
			case flushCh <- struct{}{}:
			default:
			}
		}
	}
}

func (e *Engine) watchFlushLoop(ctx context.Context, sourceID string, inc uint64, flushCh <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-flushCh:
			e.flushDirtySubtrees(sourceID, inc)
		}
	}
}

func (e *Engine) handleWatchEvent(sourceID string, inc uint64, ev platform.WatchEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		return
	}

	// If paused, bound event accumulation and fold into pausedDirty flag (Spec IDX-002, AC-IDX-05).
	if sr.status.State == model.SourceStatePaused {
		sr.pausedEvents++
		sr.pausedDirty = true
		if sr.pausedEvents >= maxPendingWatchEvents {
			sr.dirtyFull = true
			sr.dirtySubtrees = make(map[string]struct{})
		}
		return
	}

	switch ev.Kind {
	case platform.WatchEventOverflow:
		sr.status.State = model.SourceStateCatchingUp
		sr.status.Reason = "watcher event overflow; reconciling after burst settles"
		sr.overflowPending = true
		e.publishEvent(protocol.EventIndexStatus, sr.status)
		return
	case platform.WatchEventLimitReached:
		sr.status.State = model.SourceStateDegraded
		sr.status.Reason = "inotify watch limit reached; partial real-time coverage"
		sr.overflowPending = true
		e.publishEvent(protocol.EventIndexStatus, sr.status)
		return
	case platform.WatchEventRootRemoved:
		sr.status.State = model.SourceStateOffline
		sr.status.ErrorCode = model.ErrSourceOffline
		sr.status.Reason = "source root removed or unmounted"
		e.publishEvent(protocol.EventIndexStatus, sr.status)
		return
	case platform.WatchEventError:
		sr.status.State = model.SourceStateDegraded
		if ev.Err != nil {
			sr.status.Reason = ev.Err.Error()
		}
		sr.overflowPending = true
		e.publishEvent(protocol.EventIndexStatus, sr.status)
		return
	}

	// Drop excluded paths immediately in O(1) before queueing any delta work (v0.1.2).
	pathExcl := e.isWatchPathExcludedLocked(ev.Path, sr)
	oldExcl := ev.OldPath == "" || e.isWatchPathExcludedLocked(ev.OldPath, sr)
	if pathExcl && oldExcl {
		return
	}

	// Coalesce changed paths into sr.dirtyPaths for O(changed) delta overlay updates (NO full-shard rebuild!).
	if !sr.dirtyFull {
		if sr.dirtyPaths == nil {
			sr.dirtyPaths = make(map[string]struct{})
		}
		if !pathExcl && ev.Path != "" {
			sr.dirtyPaths[ev.Path] = struct{}{}
		}
		if !oldExcl && ev.OldPath != "" {
			sr.dirtyPaths[ev.OldPath] = struct{}{}
		}
		if len(sr.dirtyPaths) > 4096 {
			sr.overflowPending = true
			sr.dirtyPaths = make(map[string]struct{})
			sr.dirtySubtrees = make(map[string]struct{})
		}
	}
}

func (e *Engine) flushDirtySubtrees(sourceID string, inc uint64) {
	e.mu.Lock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc || sr.status.State == model.SourceStatePaused {
		e.mu.Unlock()
		return
	}
	full := sr.dirtyFull
	if sr.overflowPending && time.Since(sr.lastFullScan) >= minOverflowRescanCooldown {
		full = true
		sr.overflowPending = false
	}
	paths := make([]string, 0, len(sr.dirtyPaths))
	for p := range sr.dirtyPaths {
		paths = append(paths, p)
	}
	sr.dirtyFull = false
	sr.dirtyPaths = make(map[string]struct{})
	sr.dirtySubtrees = make(map[string]struct{})
	e.mu.Unlock()

	if full {
		e.scanAndReconcileSource(sourceID, inc, "reconcile_"+sourceID, false)
		return
	}
	if len(paths) == 0 {
		return
	}
	e.applyWatchDelta(sourceID, inc, paths)
}

func (e *Engine) reconcileSubtrees(sourceID string, inc uint64, subtrees []string) {
	e.mu.RLock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		e.mu.RUnlock()
		return
	}
	src := sr.source
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	polRev := e.policyRevision
	ce := e.contentEpoch
	e.mu.RUnlock()

	cs := src.FilesystemIdentity.CaseSensitive
	rootStat, rerr := platform.StatFile(src.NativeRoot)
	if rerr != nil {
		e.markSourceUnavailable(sourceID, inc, rerr)
		return
	}

	discovered := make(map[string]*IndexedEntry)
	for _, sub := range subtrees {
		if !platform.PathUnderRoot(sub, src.NativeRoot, cs) {
			sub = src.NativeRoot
		}
		_ = e.walkDirInto(sub, src, rootStat.DeviceID, allSources, globalNameEx, discovered, nil)
	}

	// Merge subtree changes under lock while respecting incarnation & policy_revision fencing.
	var toExtract []contentTask
	e.mu.Lock()
	curSR, ok := e.sources[sourceID]
	if !ok || curSR.source.Incarnation != inc || e.policyRevision != polRev {
		e.mu.Unlock()
		return
	}
	e.ensureWorkingEntriesLocked()
	e.entriesDirtySeq++

	// Remove entries under reconciled subtrees that no longer exist on disk.
	for entryID, existing := range e.entries {
		underSub := false
		for _, sub := range subtrees {
			if platform.PathUnderRoot(existing.FileRef.CurrentNativePath, sub, existing.CaseSensitive) {
				underSub = true
				break
			}
		}
		if !underSub {
			continue
		}
		if _, stillThere := discovered[entryID]; !stillThere {
			e.removeEntryLocked(entryID)
		}
	}

	// Upsert discovered entries and queue changed content docs.
	for entryID, ent := range discovered {
		prev := e.entries[entryID]
		e.entries[entryID] = ent

		if !ent.FileRef.IsDir && !ent.FileRef.IsSymlink {
			cm := EffectiveContentScope(ent.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
			if cm.Eligible {
				needExtract := false
				if prevDoc, ok := e.contentDocs[entryID]; !ok {
					needExtract = true
				} else if prev == nil ||
					prevDoc.SourceVersion.SizeBytes != ent.FileRef.FileVersion.SizeBytes ||
					prevDoc.SourceVersion.ModTimeUnixNano != ent.FileRef.FileVersion.ModTimeUnixNano ||
					prevDoc.SourceVersion.ChangeTimeUnixNano != ent.FileRef.FileVersion.ChangeTimeUnixNano ||
					prevDoc.ProfileHash != cm.ProfileHash ||
					prevDoc.ContentEpoch != ce {
					// Mark old doc stale immediately so old content never serves while pending re-extraction (TXT-005).
					e.markContentDocStaleLocked(prevDoc)
					needExtract = true
				}
				if needExtract {
					toExtract = append(toExtract, contentTask{
						entryOpaqueID:     entryID,
						fileRef:           ent.FileRef,
						nativePath:        ent.FileRef.CurrentNativePath,
						allowedRoot:       cm.AllowedRoot,
						sourceID:          cm.Source.SourceID,
						sourceIncarnation: cm.Source.Incarnation,
						policyRevision:    polRev,
						contentEpoch:      ce,
						profileHash:       cm.ProfileHash,
						policy:            cm.Source.ContentPolicy,
					})
				}
			}
		}
	}

	now := time.Now().UTC()
	curSR.status.LastSyncTime = &now
	curSR.status.CheckpointTime = &now
	curSR.status.Counts.Indexed = e.countEntriesForSourceLocked(sourceID)
	if curSR.status.State == model.SourceStateCatchingUp {
		curSR.status.State = model.SourceStateReady
		curSR.status.Reason = ""
	}
	e.mu.Unlock()

	for _, t := range toExtract {
		e.enqueueContentTask(t)
	}
	e.nameQueryCache.Clear()
	e.snippetCache.Clear()
	_ = e.publishSnapshot()
}

func (e *Engine) scanAndReconcileSource(sourceID string, inc uint64, jobID string, contentOnly bool) {
	e.mu.RLock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		e.mu.RUnlock()
		return
	}
	e.mu.RUnlock()

	// Prevent overlapping duplicate full scans on the same source (v0.1.4):
	// coalesce concurrent scan requests into at most one follow-up pass.
	if !contentOnly {
		if !sr.scanning.CompareAndSwap(false, true) {
			sr.rescanQueued.Store(true)
			return
		}
		defer sr.scanning.Store(false)
	}

	for {
		e.runSingleSourceScan(sourceID, inc, jobID, contentOnly)
		if contentOnly || !sr.rescanQueued.Swap(false) {
			return
		}
		if e.closed.Load() || e.ctx.Err() != nil {
			return
		}
		e.mu.RLock()
		cur, stillOK := e.sources[sourceID]
		paused := !stillOK || cur.source.Incarnation != inc || cur.status.State == model.SourceStatePaused
		e.mu.RUnlock()
		if paused {
			return
		}
	}
}

func (e *Engine) runSingleSourceScan(sourceID string, inc uint64, jobID string, contentOnly bool) {
	scanCtx, scanCancel := context.WithCancel(e.ctx)
	e.mu.Lock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		e.mu.Unlock()
		scanCancel()
		return
	}
	if !contentOnly {
		sr.scanCancel = scanCancel
	}
	src := sr.source
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	e.mu.Unlock()

	defer func() {
		scanCancel()
		if !contentOnly {
			e.mu.Lock()
			if cur, exists := e.sources[sourceID]; exists && cur.source.Incarnation == inc {
				cur.scanCancel = nil
			}
			e.mu.Unlock()
		}
	}()

	rootStat, err := platform.StatFile(src.NativeRoot)
	if err != nil {
		e.markSourceUnavailable(sourceID, inc, err)
		return
	}

	// Fast zero-hydration content-only pass (v0.1.3): preserves filename Counts and avoids
	// hydrating e.entries or rewriting the DZN2 filename shard when toggling/rebuilding content!
	if contentOnly {
		e.mu.RLock()
		curSR, ok := e.sources[sourceID]
		if !ok || curSR.source.Incarnation != inc || curSR.source.PolicyRevision != src.PolicyRevision || curSR.status.State == model.SourceStatePaused {
			e.mu.RUnlock()
			return
		}
		latestSources := e.sourceSliceLocked()
		latestContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
		latestPolRev := e.policyRevision
		latestCE := e.contentEpoch
		contentEnabled := curSR.source.ContentPolicy.Enabled
		e.mu.RUnlock()

		var toExtract []contentTask
		var notLocal, pending int64
		if contentEnabled {
			toExtract, notLocal, pending = e.collectContentTasksFromCurrentSnap(
				sourceID, latestSources, latestContentEx, latestPolRev, latestCE,
			)
			for _, t := range toExtract {
				e.enqueueContentTask(t)
			}
		}

		var st model.IndexStatus
		var finalCounts model.IndexCounts
		publishStatus := false
		e.mu.Lock()
		if curSR, ok := e.sources[sourceID]; ok && curSR.source.Incarnation == inc {
			now := time.Now().UTC()
			curSR.status.Counts.NotLocal = notLocal
			curSR.status.Counts.PendingExtract = pending
			curSR.status.LastSyncTime = &now
			if curSR.status.State != model.SourceStateDegraded && curSR.status.State != model.SourceStatePaused {
				curSR.status.State = model.SourceStateReady
				curSR.status.Reason = ""
				curSR.status.ErrorCode = ""
			}
			if pending > 0 {
				curSR.status.Stage = model.IndexStageExtracting
			} else {
				curSR.status.Stage = model.IndexStageReady
			}
			st = curSR.status
			finalCounts = curSR.status.Counts
			publishStatus = true
		}
		e.mu.Unlock()
		if publishStatus {
			e.publishEvent(protocol.EventIndexStatus, st)
		}
		e.publishEvent(protocol.EventJobProgress, protocol.JobProgressEvent{
			JobID:    jobID,
			SourceID: sourceID,
			Kind:     "content_scan",
			Done:     true,
			Counts:   finalCounts,
		})
		return
	}

	// Temporarily raise GC headroom during full scans so large builds never GC-thrash,
	// then restore lean idle discipline once publish finishes (v0.1.6).
	if !contentOnly {
		e.enterScanGCMode()
		defer e.leaveScanGCMode()
	}

	var counts model.IndexCounts
	effectiveMode, fallbackReason := e.resolveEffectiveSourceModeLive(e.ctx, src, true)
	var ntfsCP *ntfshelper.JournalCheckpoint

	// Build source bitmask table once for pointer-free CompactWalkBuilder (shared by NTFS & walk modes!).
	sourceList := make([]string, 0, len(allSources))
	for _, s := range allSources {
		sourceList = append(sourceList, s.SourceID)
	}
	sort.Strings(sourceList)
	sourceBit := make(map[string]uint32, len(sourceList))
	for i, id := range sourceList {
		if i < 32 {
			sourceBit[id] = uint32(1) << uint(i)
		}
	}
	walkedSingle := len(allSources) == 1 && allSources[0].SourceID == src.SourceID
	walkBuilder := NewCompactWalkBuilder(1024)

	reportProgress := e.newScanProgressReporter(sourceID, inc, jobID, effectiveMode, &counts)
	reportProgress(true)

	usedNTFS := false
	if effectiveMode == model.SourceModeNTFSAccelerated {
		cp, nerr := e.enumRootViaNTFSHelperCompact(
			scanCtx, src, allSources, globalNameEx, sourceBit, walkBuilder, &counts,
			func() { reportProgress(false) },
		)
		if nerr == nil {
			usedNTFS = true
			ntfsCP = cp
		} else if errors.Is(nerr, context.Canceled) {
			return
		} else {
			// Graceful fallback to ordinary directory walk mode (Spec IDX-005).
			walkBuilder = NewCompactWalkBuilder(1024)
			counts = model.IndexCounts{}
			effectiveMode = model.SourceModeDirectoryWalk
			fallbackReason = fmt.Sprintf("NTFS helper fallback (%v); using ordinary directory walk", nerr)
			e.mu.Lock()
			if sr, ok := e.sources[sourceID]; ok && sr.source.Incarnation == inc {
				sr.ntfsFallbackAt = time.Now()
			}
			e.mu.Unlock()
			reportProgress = e.newScanProgressReporter(sourceID, inc, jobID, effectiveMode, &counts)
			reportProgress(true)
		}
	}
	if !usedNTFS {
		// Ordinary directory walk mode: stream directly into pointer-free CompactWalkBuilder
		// using batched FindFirstFileExW (zero per-file CreateFileW) + low-priority pacing (v0.1.2).
		if werr := e.walkDirCompact(
			scanCtx, src.NativeRoot, src, rootStat.DeviceID, allSources, globalNameEx, sourceBit,
			walkBuilder, &counts, true, func() { reportProgress(false) },
		); werr != nil {
			if errors.Is(werr, context.Canceled) {
				return
			}
		}
	}
	if scanCtx.Err() != nil {
		return
	}
	e.publishCompactScan(sourceID, inc, src.PolicyRevision, walkBuilder, walkedSingle, counts, effectiveMode, fallbackReason, ntfsCP, jobID)
	return
}

func (e *Engine) walkDirInto(
	startDir string,
	src model.Source,
	rootDev uint64,
	allSources []model.Source,
	globalNameEx []string,
	out map[string]*IndexedEntry,
	counts *model.IndexCounts,
) error {
	cs := src.FilesystemIdentity.CaseSensitive
	return filepath.WalkDir(startDir, func(p string, d fs.DirEntry, err error) error {
		if e.ctx.Err() != nil {
			return e.ctx.Err()
		}
		if err != nil {
			if counts != nil {
				counts.Inaccessible++
			}
			return nil
		}
		if counts != nil {
			counts.Scanned++
		}
		// Never index virtual mounts or own index/state dirs (IDX-001).
		if platform.IsVirtualOrExcludedMount(p) {
			if counts != nil {
				counts.Excluded++
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		for _, prot := range e.protectedPaths {
			if prot != "" && platform.PathUnderRoot(p, prot, platform.DefaultCaseSensitive()) {
				if counts != nil {
					counts.Excluded++
				}
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}

		// Lstat without following symlinks/junctions (Spec IDX-001, AC-QRY-03).
		fid, serr := platform.StatFile(p)
		if serr != nil {
			if counts != nil {
				counts.Inaccessible++
			}
			return nil
		}

		// Do not cross mount boundaries unless explicitly allowed (Spec IDX-001).
		if p != src.NativeRoot && !src.NamePolicy.CrossMountPoints && !platform.SameFilesystem(rootDev, fid.DeviceID) {
			if counts != nil {
				counts.Excluded++
			}
			if fid.IsDir {
				return filepath.SkipDir
			}
			return nil
		}

		memberships := EffectiveNameMembership(p, allSources, globalNameEx, e.protectedPaths)
		if len(memberships) == 0 {
			if counts != nil {
				counts.Excluded++
			}
			// Only SkipDir if no enabled child source lives underneath this excluded directory!
			if fid.IsDir && !hasEnabledChildSourceUnder(p, allSources) {
				return filepath.SkipDir
			}
			return nil
		}

		rawBytes := []byte(p)
		opaqueEntryID := platform.ComputeOpaqueEntryID(defaultDomainID, rawBytes, cs)
		opaqueObjID := platform.ComputeOpaqueObjectID(defaultDomainID, fid, rawBytes, cs)
		name := filepath.Base(p)
		parent := filepath.Dir(p)
		cls := query.ClassifyFile(name, fid.IsDir && !fid.IsSymlink)

		ent := &IndexedEntry{
			ObjectID: fid.ObjectID,
			FileRef: model.FileRef{
				IndexDomainID:          defaultDomainID,
				OpaqueObjectID:         opaqueObjID,
				OpaqueEntryID:          opaqueEntryID,
				IdentityStable:         fid.IdentityStable,
				SourceMemberships:      memberships,
				CurrentNativePath:      p,
				CurrentNativePathBytes: rawBytes,
				FileVersion: model.FileVersion{
					SizeBytes:          fid.SizeBytes,
					SizeKnown:          fid.SizeKnown,
					ModTimeUnixNano:    fid.ModTimeUnixNano,
					ChangeTimeUnixNano: fid.ChangeTimeUnixNano,
				},
				IsDir:     fid.IsDir && !fid.IsSymlink,
				IsSymlink: fid.IsSymlink,
				IsOffline: fid.IsOffline,
			},
			Name:          name,
			NameFold:      FoldMatchKey(name),
			ParentPath:    parent,
			PathFold:      FoldMatchKey(p),
			TypeGroup:     cls.TypeGroup,
			Extension:     cls.CompoundExt,
			CaseSensitive: cs,
		}
		out[opaqueEntryID] = ent

		// Record symlinks/junctions themselves, NEVER recurse into them (Spec IDX-001, AC-QRY-03).
		if fid.IsSymlink && d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

func hasEnabledChildSourceUnder(dir string, sources []model.Source) bool {
	for _, s := range sources {
		if !s.NamePolicy.Enabled {
			continue
		}
		if platform.PathUnderRoot(s.NativeRoot, dir, s.FilesystemIdentity.CaseSensitive) &&
			platform.CanonicalComparePath(s.NativeRoot, s.FilesystemIdentity.CaseSensitive) != platform.CanonicalComparePath(dir, s.FilesystemIdentity.CaseSensitive) {
			return true
		}
	}
	return false
}

func (e *Engine) markSourceUnavailable(sourceID string, inc uint64, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sr, ok := e.sources[sourceID]
	if !ok || sr.source.Incarnation != inc {
		return
	}
	if os.IsNotExist(err) {
		sr.status.State = model.SourceStateOffline
		sr.status.ErrorCode = model.ErrSourceOffline
		sr.status.Reason = "source path unavailable or offline"
		e.recordError(model.ErrSourceOffline)
	} else if os.IsPermission(err) {
		sr.status.State = model.SourceStatePermissionDenied
		sr.status.ErrorCode = model.ErrPermissionDenied
		sr.status.Reason = err.Error()
		e.recordError(model.ErrPermissionDenied)
	} else {
		sr.status.State = model.SourceStateError
		sr.status.ErrorCode = model.ErrInternal
		sr.status.Reason = err.Error()
		e.recordError(model.ErrInternal)
	}
	e.publishEvent(protocol.EventIndexStatus, sr.status)
}

func (e *Engine) ensureWorkingEntriesLocked() {
	if e.entries != nil {
		return
	}
	e.snapMu.RLock()
	snap := e.currentSnap
	if snap == nil {
		e.snapMu.RUnlock()
		e.entries = make(map[string]*IndexedEntry)
		return
	}
	rid, ok := snap.Acquire(nil)
	e.snapMu.RUnlock()
	if !ok {
		e.entries = make(map[string]*IndexedEntry)
		return
	}
	defer snap.Release(rid)

	ni := snap.NameIndex
	n := 0
	if ni != nil {
		n = ni.Count()
	}
	deltaSnap := e.getDeltaSnapshot(snap.Generation)
	capHint := n
	if deltaSnap != nil {
		capHint += len(deltaSnap.Upserts)
	}
	e.entries = make(map[string]*IndexedEntry, capHint)
	if n > 0 {
		scratch := make([]byte, 0, 512)
		for i := 0; i < n; i++ {
			if deltaSnap != nil && deltaSnap.IsMasked(uint32(i)) {
				continue
			}
			ent := ni.MaterializeEntry(uint32(i), scratch)
			e.entries[ent.FileRef.OpaqueEntryID] = &ent
		}
	}
	if deltaSnap != nil {
		for _, uent := range deltaSnap.Upserts {
			cp := *uent
			e.entries[cp.FileRef.OpaqueEntryID] = &cp
		}
	}
}

func (e *Engine) recomputeMembershipsAndPrune() {
	e.mu.Lock()
	e.ensureWorkingEntriesLocked()
	e.entriesDirtySeq++
	allSources := e.sourceSliceLocked()
	globalNameEx := append([]string(nil), e.globalNameExcludeGlobs...)
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)

	for entryID, ent := range e.entries {
		m := EffectiveNameMembership(ent.FileRef.CurrentNativePath, allSources, globalNameEx, e.protectedPaths)
		if len(m) == 0 {
			e.removeEntryLocked(entryID)
			continue
		}
		ent.FileRef.SourceMemberships = m
		// Prune content document if no longer in effective content scope (Spec TXT-005).
		if _, hasDoc := e.contentDocs[entryID]; hasDoc {
			cm := EffectiveContentScope(ent.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
			if !cm.Eligible {
				delete(e.contentDocs, entryID)
				if txt, ok := e.contentTexts[entryID]; ok {
					e.contentBytes -= int64(len(txt))
					delete(e.contentTexts, entryID)
				}
				e.contentDirty = true
			}
		}
	}
	for id, sr := range e.sources {
		sr.status.Counts.Indexed = e.countEntriesForSourceLocked(id)
	}
	e.mu.Unlock()
}

// recomputeContentPrune removes any indexed content documents no longer eligible under current
// content policies WITHOUT hydrating e.entries from DZN2 (v0.1.3), and refreshes Counts.Extracted.
func (e *Engine) recomputeContentPrune() bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	allSources := e.sourceSliceLocked()
	globalContentEx := append([]string(nil), e.globalContentExcludeGlobs...)
	pruned := false

	for entryID, doc := range e.contentDocs {
		cm := EffectiveContentScope(doc.FileRef.CurrentNativePath, allSources, globalContentEx, e.protectedPaths)
		if !cm.Eligible {
			delete(e.contentDocs, entryID)
			if txt, ok := e.contentTexts[entryID]; ok {
				e.contentBytes -= int64(len(txt))
				delete(e.contentTexts, entryID)
			}
			e.contentDirty = true
			pruned = true
		}
	}

	extractedBySrc := make(map[string]int64, len(e.sources))
	for _, doc := range e.contentDocs {
		if doc.Status == model.ContentStatusIndexed || doc.Status == model.ContentStatusTruncated {
			for _, sid := range doc.FileRef.SourceMemberships {
				extractedBySrc[sid]++
			}
		}
	}
	for id, sr := range e.sources {
		sr.status.Counts.Extracted = extractedBySrc[id]
		if !sr.source.ContentPolicy.Enabled {
			sr.status.Counts.PendingExtract = 0
		}
	}
	return pruned
}

// markContentDocStaleLocked marks doc stale and decrements per-source Extracted/Truncated counts
// in O(1) so re-extraction or format-group narrowing never double-counts or drifts.
func (e *Engine) markContentDocStaleLocked(doc *model.ContentDocument) {
	if doc == nil || doc.Status == model.ContentStatusStale {
		return
	}
	wasExtracted := doc.Status == model.ContentStatusIndexed || doc.Status == model.ContentStatusTruncated
	wasTruncated := doc.Status == model.ContentStatusTruncated
	doc.Status = model.ContentStatusStale
	if wasExtracted {
		for _, sid := range doc.FileRef.SourceMemberships {
			if sr, ok := e.sources[sid]; ok {
				if sr.status.Counts.Extracted > 0 {
					sr.status.Counts.Extracted--
				}
				if wasTruncated && sr.status.Counts.Truncated > 0 {
					sr.status.Counts.Truncated--
				}
			}
		}
	}
}

func (e *Engine) removeEntryLocked(entryID string) {
	delete(e.entries, entryID)
	if _, hadDoc := e.contentDocs[entryID]; hadDoc {
		delete(e.contentDocs, entryID)
		e.contentDirty = true
	}
	if txt, ok := e.contentTexts[entryID]; ok {
		e.contentBytes -= int64(len(txt))
		delete(e.contentTexts, entryID)
		e.contentDirty = true
	}
}

func (e *Engine) countEntriesForSourceLocked(sourceID string) int64 {
	if e.entries != nil {
		var n int64
		for _, ent := range e.entries {
			if containsString(ent.FileRef.SourceMemberships, sourceID) {
				n++
			}
		}
		return n
	}
	e.snapMu.RLock()
	snap := e.currentSnap
	if snap == nil || snap.NameIndex == nil {
		e.snapMu.RUnlock()
		return 0
	}
	rid, ok := snap.Acquire(nil)
	e.snapMu.RUnlock()
	if !ok {
		return 0
	}
	defer snap.Release(rid)
	ni := snap.NameIndex
	bitIdx := -1
	for i, s := range ni.Sources() {
		if s == sourceID {
			bitIdx = i
			break
		}
	}
	if bitIdx < 0 || bitIdx >= 32 {
		return 0
	}
	mask := uint32(1) << uint(bitIdx)
	var n int64
	for i := 0; i < ni.Count(); i++ {
		if ni.SourceMask(uint32(i))&mask != 0 {
			n++
		}
	}
	return n
}

func (e *Engine) enqueueContentTask(t contentTask) {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	// Coalesce by entryOpaqueID; bound task queue size to TaskLogBudgetBytes (Spec §15.2, AC-MEM-04).
	if _, exists := e.taskQueue[t.entryOpaqueID]; !exists {
		if e.taskLogSize >= e.limits.TaskLogBudgetBytes {
			// Fold overflow into dirty source marker instead of unbounded memory growth.
			return
		}
		e.taskOrder = append(e.taskOrder, t.entryOpaqueID)
		e.taskLogSize += int64(len(t.nativePath) + 256)
	}
	e.taskQueue[t.entryOpaqueID] = t
	select {
	case e.taskSignal <- struct{}{}:
	default:
	}
}

func (e *Engine) clearContentQueue() {
	e.taskMu.Lock()
	e.taskQueue = make(map[string]contentTask)
	e.taskOrder = nil
	e.taskLogSize = 0
	e.taskMu.Unlock()
}

func (e *Engine) dropQueuedTasksForSource(sourceID string) {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	kept := make([]string, 0, len(e.taskOrder))
	for _, id := range e.taskOrder {
		if t, ok := e.taskQueue[id]; ok {
			if t.sourceID == sourceID {
				delete(e.taskQueue, id)
				e.taskLogSize -= int64(len(t.nativePath) + 256)
				continue
			}
			kept = append(kept, id)
		}
	}
	if e.taskLogSize < 0 {
		e.taskLogSize = 0
	}
	e.taskOrder = kept
}

func (e *Engine) popContentTask() (contentTask, bool) {
	e.taskMu.Lock()
	defer e.taskMu.Unlock()
	for len(e.taskOrder) > 0 {
		id := e.taskOrder[0]
		e.taskOrder = e.taskOrder[1:]
		if t, ok := e.taskQueue[id]; ok {
			delete(e.taskQueue, id)
			e.taskLogSize -= int64(len(t.nativePath) + 256)
			if e.taskLogSize < 0 {
				e.taskLogSize = 0
			}
			e.contentBusy = true
			return t, true
		}
	}
	return contentTask{}, false
}

func (e *Engine) contentWorkerLoop() {
	defer e.wg.Done()
	defer func() {
		e.taskMu.Lock()
		e.contentBusy = false
		e.contentDirtyPublish = false
		e.taskMu.Unlock()
	}()
	publishTicker := time.NewTicker(200 * time.Millisecond)
	defer publishTicker.Stop()

	touchedSources := make(map[string]struct{})
	processedSinceEmit := 0
	var lastProgressEmit time.Time

	emitContentProgress := func(sourceID string, force bool) {
		now := time.Now()
		if !force && processedSinceEmit < 5 && !lastProgressEmit.IsZero() && now.Sub(lastProgressEmit) < 250*time.Millisecond {
			return
		}
		processedSinceEmit = 0
		lastProgressEmit = now

		var st model.IndexStatus
		publish := false
		e.mu.Lock()
		if sr, ok := e.sources[sourceID]; ok {
			if sr.status.Counts.PendingExtract > 0 {
				sr.status.Stage = model.IndexStageExtracting
			} else if sr.status.State == model.SourceStateReady {
				sr.status.Stage = model.IndexStageReady
			}
			st = sr.status
			publish = true
		}
		e.mu.Unlock()
		if publish {
			e.publishEvent(protocol.EventIndexStatus, st)
			e.publishEvent(protocol.EventJobProgress, protocol.JobProgressEvent{
				JobID:    "content_" + sourceID,
				SourceID: sourceID,
				Kind:     "content",
				Done:     st.Counts.PendingExtract == 0,
				Counts:   st.Counts,
			})
		}
	}

	flushPublish := func() {
		e.taskMu.Lock()
		needPub := e.contentDirtyPublish
		queueEmpty := len(e.taskOrder) == 0
		if !needPub {
			if queueEmpty {
				e.contentBusy = false
			}
			e.taskMu.Unlock()
			if queueEmpty && len(touchedSources) > 0 {
				for sid := range touchedSources {
					e.mu.Lock()
					if sr, ok := e.sources[sid]; ok {
						sr.status.Counts.PendingExtract = 0
						if sr.status.State == model.SourceStateReady {
							sr.status.Stage = model.IndexStageReady
						}
					}
					e.mu.Unlock()
					emitContentProgress(sid, true)
					delete(touchedSources, sid)
				}
			}
			return
		}
		e.contentDirtyPublish = false
		e.contentBusy = true
		e.taskMu.Unlock()

		_ = e.publishSnapshot()

		e.taskMu.Lock()
		drained := len(e.taskOrder) == 0 && !e.contentDirtyPublish
		if drained {
			e.contentBusy = false
		}
		e.taskMu.Unlock()

		if drained && len(touchedSources) > 0 {
			for sid := range touchedSources {
				e.mu.Lock()
				if sr, ok := e.sources[sid]; ok {
					sr.status.Counts.PendingExtract = 0
					if sr.status.State == model.SourceStateReady {
						sr.status.Stage = model.IndexStageReady
					}
				}
				e.mu.Unlock()
				emitContentProgress(sid, true)
				delete(touchedSources, sid)
			}
		}
	}

	for {
		t, ok := e.popContentTask()
		if ok {
			processed := e.processContentTask(t)
			touchedSources[t.sourceID] = struct{}{}
			processedSinceEmit++
			emitContentProgress(t.sourceID, false)
			e.taskMu.Lock()
			if processed {
				e.contentDirtyPublish = true
			}
			if len(e.taskOrder) == 0 && !e.contentDirtyPublish {
				e.contentBusy = false
			}
			e.taskMu.Unlock()
			continue
		}
		flushPublish()
		select {
		case <-e.ctx.Done():
			return
		case <-e.taskSignal:
		case <-publishTicker.C:
			flushPublish()
		}
	}
}

func (e *Engine) processContentTask(t contentTask) bool {
	// Pre-extract fencing check.
	if !e.taskStillValid(t) {
		return false
	}

	// Disk budget check (Spec §15.2, AC-MEM-04): stop new extractions if budget reached, never fabricate complete.
	if e.indexDisk.Load() >= e.limits.ContentDiskBudgetBytes {
		e.recordError(model.ErrBudgetExceeded)
		e.mu.Lock()
		if sr, ok := e.sources[t.sourceID]; ok {
			sr.status.Coverage.BudgetExhausted = true
			sr.status.Coverage.Complete = false
			sr.status.Coverage.State = model.CoverageBudgetExhausted
			sr.status.Reason = "content index disk budget reached; new extractions paused"
		}
		e.mu.Unlock()
		return false
	}

	if free, _, err := platform.CheckDiskSpace(e.indexDir); err == nil && free < diskReserveSafetyBytes {
		e.recordError(model.ErrBudgetExceeded)
		return false
	}

	out, err := e.extractor.Extract(e.ctx, ExtractInput{
		NativePath:            t.nativePath,
		AllowedRoot:           t.allowedRoot,
		Encoding:              t.policy.ExplicitEncoding,
		FormatGroups:          t.policy.FormatGroups,
		MaxPlainRawBytes:      t.policy.MaxPlainRawBytes,
		MaxPlainTextBytes:     t.policy.MaxPlainTextBytes,
		MaxContainerRawBytes:  t.policy.MaxContainerRawBytes,
		MaxContainerTextBytes: t.policy.MaxContainerTextBytes,
		Priority:              PriorityBackground,
	})
	if err != nil || out == nil {
		return false
	}

	// Publish-boundary fencing re-check (Spec TXT-005, AC-TXT-10): drop result if source was removed,
	// re-added (new incarnation), policy changed, or content_epoch bumped while extracting!
	e.mu.Lock()
	defer e.mu.Unlock()
	sr, ok := e.sources[t.sourceID]
	if !ok ||
		sr.source.Incarnation != t.sourceIncarnation ||
		e.policyRevision != t.policyRevision ||
		e.contentEpoch != t.contentEpoch ||
		!sr.source.ContentPolicy.Enabled {
		return false
	}
	fileRef := t.fileRef
	if fileRef.OpaqueEntryID == "" {
		if ent, ok := e.entries[t.entryOpaqueID]; ok {
			fileRef = ent.FileRef
		} else {
			return false
		}
	}

	totalRaw := out.TotalRawBytes
	doc := &model.ContentDocument{
		FileRef:          fileRef,
		ExtractorID:      out.ExtractorID,
		ExtractorVersion: out.ExtractorVersion,
		SourceVersion:    out.Version,
		Coverage: model.ContentCoverage{
			IndexedBytes: out.IndexedBytes,
			TotalBytes:   &totalRaw,
			Truncated:    out.Truncated,
			Reason:       out.Reason,
		},
		Generation:        e.generation + 1,
		PolicyRevision:    t.policyRevision,
		ContentEpoch:      t.contentEpoch,
		SourceIncarnation: t.sourceIncarnation,
		ProfileHash:       t.profileHash,
		Status:            out.Status,
		ErrorCode:         out.ErrorCode,
		ErrorReason:       out.Reason,
		IndexedAt:         time.Now().UTC(),
	}
	prevDoc := e.contentDocs[t.entryOpaqueID]
	e.contentDocs[t.entryOpaqueID] = doc

	if prev, ok := e.contentTexts[t.entryOpaqueID]; ok {
		e.contentBytes -= int64(len(prev))
		delete(e.contentTexts, t.entryOpaqueID)
	}
	if out.Text != "" && (out.Status == model.ContentStatusIndexed || out.Status == model.ContentStatusTruncated) {
		folded := FoldMatchKey(out.Text)
		e.contentTexts[t.entryOpaqueID] = folded
		e.contentBytes += int64(len(folded))
	}
	e.contentDirty = true

	if prevDoc != nil {
		if prevDoc.Status == model.ContentStatusIndexed || prevDoc.Status == model.ContentStatusTruncated {
			if sr.status.Counts.Extracted > 0 {
				sr.status.Counts.Extracted--
			}
		}
		if prevDoc.Status == model.ContentStatusTruncated && sr.status.Counts.Truncated > 0 {
			sr.status.Counts.Truncated--
		}
	}
	if sr.status.Counts.PendingExtract > 0 {
		sr.status.Counts.PendingExtract--
	}
	switch out.Status {
	case model.ContentStatusIndexed:
		sr.status.Counts.Extracted++
	case model.ContentStatusTruncated:
		sr.status.Counts.Extracted++
		sr.status.Counts.Truncated++
	case model.ContentStatusEncodingUnsupported:
		sr.status.Counts.EncodingUnsupported++
		sr.status.Counts.Skipped++
	case model.ContentStatusFormatUnsupported:
		sr.status.Counts.FormatUnsupported++
		sr.status.Counts.Skipped++
	case model.ContentStatusNotLocal:
		sr.status.Counts.NotLocal++
		sr.status.Counts.Skipped++
	case model.ContentStatusTooLarge, model.ContentStatusSkipped, model.ContentStatusEncrypted, model.ContentStatusScannedNoText:
		sr.status.Counts.Skipped++
	default:
		sr.status.Counts.Failed++
	}
	return true
}

func (e *Engine) taskStillValid(t contentTask) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	sr, ok := e.sources[t.sourceID]
	if !ok {
		return false
	}
	return sr.source.Incarnation == t.sourceIncarnation &&
		e.policyRevision == t.policyRevision &&
		e.contentEpoch == t.contentEpoch &&
		sr.source.ContentPolicy.Enabled
}

// publishSnapshot writes immutable compact binary DZN2 filename + DZC content shards atomically,
// immediately drops transient working Go maps, and calls runtime.GC + debug.FreeOSMemory to return
// build heap arenas to the OS (v0.1.0 memory discipline; enforces max 1 old generation for active readers).
func (e *Engine) publishSnapshot() error {
	e.publishMu.Lock()
	defer e.publishMu.Unlock()

	e.mu.Lock()
	e.generation++
	gen := e.generation
	polRev := e.policyRevision
	ce := e.contentEpoch

	// Build sorted source table for compact 32-bit membership masks.
	sourceList := make([]string, 0, len(e.sources))
	for id := range e.sources {
		sourceList = append(sourceList, id)
	}
	sort.Strings(sourceList)
	sourceBit := make(map[string]uint32, len(sourceList))
	for i, id := range sourceList {
		if i < 32 {
			sourceBit[id] = uint32(1) << uint(i)
		}
	}

	// Extract transient filename working map (if mutated).
	// IMPORTANT: Do NOT clear e.entries until AFTER e.currentSnap is swapped so concurrent
	// mutations cannot hydrate from a stale snapshot and drop entries!
	var compactInputs []CompactEntryInput
	namesMutated := e.entries != nil
	capturedDirtySeq := e.entriesDirtySeq
	if namesMutated {
		compactInputs = make([]CompactEntryInput, 0, len(e.entries))
		for _, ent := range e.entries {
			var mask uint32
			for _, sid := range ent.FileRef.SourceMemberships {
				mask |= sourceBit[sid]
			}
			compactInputs = append(compactInputs, CompactEntryInput{
				NativePath:      ent.FileRef.CurrentNativePath,
				ParentPath:      ent.ParentPath,
				Name:            ent.Name,
				ObjectID:        ent.ObjectID,
				SizeBytes:       ent.FileRef.FileVersion.SizeBytes,
				ModTimeUnixNano: ent.FileRef.FileVersion.ModTimeUnixNano,
				TypeGroup:       ent.TypeGroup,
				Extension:       ent.Extension,
				SourceMask:      mask,
				IsDir:           ent.FileRef.IsDir,
				IsSymlink:       ent.FileRef.IsSymlink,
				IsOffline:       ent.FileRef.IsOffline,
				SizeKnown:       ent.FileRef.FileVersion.SizeKnown,
				IdentityStable:  ent.FileRef.IdentityStable,
				CaseSensitive:   ent.CaseSensitive,
			})
		}
	}

	prevNameFile := e.currentNameShard
	prevNameSHA := e.currentNameSHA256
	prevNameCount := e.currentNameCount

	contentMutated := e.contentDirty || len(e.contentDocs) > 0
	var contentRecs []ContentRecord
	var contentTG *TrigramIndex
	if contentMutated && len(e.contentDocs) > 0 {
		contentRecs = make([]ContentRecord, 0, len(e.contentDocs))
		for _, doc := range e.contentDocs {
			contentRecs = append(contentRecs, ContentRecord{Document: *doc})
		}
		sort.Slice(contentRecs, func(i, j int) bool {
			return contentRecs[i].Document.FileRef.OpaqueEntryID < contentRecs[j].Document.FileRef.OpaqueEntryID
		})
		contentBuilder := NewTrigramBuilder()
		for i := range contentRecs {
			docID := uint32(i)
			contentRecs[i].DocID = docID
			eid := contentRecs[i].Document.FileRef.OpaqueEntryID
			if txt, ok := e.contentTexts[eid]; ok && txt != "" {
				contentBuilder.Add(docID, txt)
			}
		}
		contentTG = contentBuilder.Build()
	}
	e.contentDirty = false

	for _, sr := range e.sources {
		sr.status.Generation = gen
	}
	e.mu.Unlock()

	var (
		nameFile  string
		nameSHA   string
		nameBytes int64
		nameCount int
		nameIndex *MappedNameIndex
		err       error
	)

	if namesMutated {
		nameFile = fmt.Sprintf("gen_%d_names.dzn", gen)
		nameCount = len(compactInputs)
		nameSHA, nameBytes, err = WriteDZN2Shard(e.indexDir, nameFile, sourceList, compactInputs)
		compactInputs = nil // Release transient build slice right after writing!
		if err != nil {
			return err
		}
		nameIndex, err = OpenDZN2Mapped(filepath.Join(e.indexDir, nameFile), "")
		if err != nil {
			return err
		}
		e.mu.Lock()
		e.currentNameShard = nameFile
		e.currentNameSHA256 = nameSHA
		e.currentNameCount = nameCount
		e.mu.Unlock()
	} else if prevNameFile != "" {
		// Content-only publish: reuse already-verified DZN2 binary shard without re-hashing!
		nameFile = prevNameFile
		nameSHA = prevNameSHA
		nameCount = prevNameCount
		nameIndex, err = OpenDZN2Mapped(filepath.Join(e.indexDir, nameFile), "")
		if err != nil {
			return err
		}
		nameBytes = nameIndex.SizeBytesOnDisk()
	}

	var (
		contentFile  string
		contentSHA   string
		contentBytes int64
		contentMap   platform.MappedFile
		contentView  *MappedTrigramView
		decodedDocs  []ContentRecord
	)
	if len(contentRecs) > 0 {
		contentFile = fmt.Sprintf("gen_%d_content.dzc", gen)
		contentSHA, contentBytes, err = writeContentShardFile(e.indexDir, contentFile, contentRecs, contentTG)
		contentRecs = nil
		contentTG = nil
		if err != nil {
			if nameIndex != nil {
				_ = nameIndex.Close()
			}
			return err
		}
		contentMap, contentView, err = openContentShardMapped(filepath.Join(e.indexDir, contentFile), contentSHA, &decodedDocs)
		if err != nil {
			if nameIndex != nil {
				_ = nameIndex.Close()
			}
			return err
		}
	}

	manifest := GenerationManifest{
		IndexFormatVersion: DZN2FormatVersion,
		SeekfsBaseline:     model.SeekfsBaseline,
		ForkVersion:        model.ForkVersion,
		Generation:         gen,
		PolicyRevision:     polRev,
		ContentEpoch:       ce,
		NameShardFile:      nameFile,
		NameShardSHA256:    nameSHA,
		NameEntryCount:     nameCount,
		ContentShardFile:   contentFile,
		ContentShardSHA256: contentSHA,
		ContentDocCount:    len(decodedDocs),
		PublishedAt:        time.Now().UTC(),
	}
	if err := WriteManifestAtomically(e.indexDir, manifest); err != nil {
		if nameIndex != nil {
			_ = nameIndex.Close()
		}
		if contentMap != nil {
			_ = contentMap.Close()
		}
		return err
	}

	var nameTGView *MappedTrigramView
	if nameIndex != nil {
		nameTGView = nameIndex.Trigrams()
	}
	newSnap := &Snapshot{
		Generation:         gen,
		PolicyRevision:     polRev,
		ContentEpoch:       ce,
		NameIndex:          nameIndex,
		NameTrigrams:       nameTGView,
		ContentDocs:        decodedDocs,
		ContentTrigrams:    contentView,
		ContentShardFile:   contentFile,
		ContentShardSHA256: contentSHA,
		contentMap:         contentMap,
		diskBytes:          nameBytes + contentBytes,
		activeCancel:       make(map[uint64]func()),
	}
	newSnap.refs.Store(1)

	// Swap snapshots enforcing MAX 1 old generation retained for active readers (Spec IDX-003, AC-QRY-08).
	if namesMutated {
		e.swapSnapshotAndResetDelta(newSnap, 0)
		e.fullPublishes.Add(1)
	} else {
		e.swapSnapshotPreserveDelta(newSnap)
	}

	// Release transient e.entries ONLY AFTER e.currentSnap is live AND no concurrent mutation happened!
	releasedEntries := false
	if namesMutated {
		e.mu.Lock()
		if e.entriesDirtySeq == capturedDirtySeq {
			e.entries = nil
			e.publishedEntriesSeq = capturedDirtySeq
			releasedEntries = true
		}
		e.mu.Unlock()
	}

	totalDisk := nameBytes + contentBytes
	e.snapMu.RLock()
	if e.oldSnap != nil {
		totalDisk += e.oldSnap.DiskBytes()
	}
	e.snapMu.RUnlock()
	e.indexDisk.Store(totalDisk)

	// Prune obsolete shard files from generations older than active current/reused shards.
	e.pruneOldShardFiles(gen, nameFile, contentFile)

	// Immediately release transient build heap & trim OS working set asynchronously after publish.
	e.touchActivity()
	if releasedEntries && nameCount >= 500 {
		e.scheduleAsyncTrim()
	}
	return nil
}

func (e *Engine) pruneOldShardFiles(currentGen uint64, keepNameFile, keepContentFile string) {
	entries, err := os.ReadDir(e.indexDir)
	if err != nil {
		return
	}
	keepCur := fmt.Sprintf("gen_%d_", currentGen)
	keepPrev := ""
	if currentGen > 1 {
		keepPrev = fmt.Sprintf("gen_%d_", currentGen-1)
	}
	for _, de := range entries {
		name := de.Name()
		if !strings.HasPrefix(name, "gen_") {
			continue
		}
		if name == keepNameFile || name == keepContentFile ||
			strings.HasPrefix(name, keepCur) || (keepPrev != "" && strings.HasPrefix(name, keepPrev)) {
			continue
		}
		_ = os.Remove(filepath.Join(e.indexDir, name))
	}
}

func (e *Engine) cleanLegacyShards() {
	entries, err := os.ReadDir(e.indexDir)
	if err != nil {
		return
	}
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, "gen_") || name == "manifest.json" {
			_ = os.Remove(filepath.Join(e.indexDir, name))
		}
	}
}

func (e *Engine) loadCommittedGeneration() error {
	manifest, err := ReadManifest(e.indexDir)
	if err != nil {
		if os.IsNotExist(err) {
			e.snapMu.Lock()
			e.currentSnap = NewEmptySnapshot(0, e.policyRevision, e.contentEpoch)
			e.snapMu.Unlock()
			return nil
		}
		return err
	}

	var nameIndex *MappedNameIndex
	if manifest.NameShardFile != "" {
		nameIndex, err = OpenDZN2Mapped(filepath.Join(e.indexDir, manifest.NameShardFile), manifest.NameShardSHA256)
		if err != nil {
			return err
		}
	}

	var contentRecs []ContentRecord
	var contentMap platform.MappedFile
	var contentView *MappedTrigramView
	if manifest.ContentShardFile != "" {
		contentMap, contentView, err = openContentShardMapped(filepath.Join(e.indexDir, manifest.ContentShardFile), manifest.ContentShardSHA256, &contentRecs)
		if err != nil {
			if nameIndex != nil {
				_ = nameIndex.Close()
			}
			return err
		}
	}

	e.mu.Lock()
	e.generation = manifest.Generation
	e.currentNameShard = manifest.NameShardFile
	e.currentNameSHA256 = manifest.NameShardSHA256
	e.currentNameCount = manifest.NameEntryCount
	// ZERO Go heap copy of filename entries on startup — they remain purely zero-copy mmap'd!
	e.entries = nil
	for i := range contentRecs {
		rec := contentRecs[i]
		if rec.Document.ContentEpoch == e.contentEpoch {
			docCopy := rec.Document
			e.contentDocs[docCopy.FileRef.OpaqueEntryID] = &docCopy
		}
	}
	e.mu.Unlock()

	var diskBytes int64
	if nameIndex != nil {
		diskBytes += nameIndex.SizeBytesOnDisk()
	}
	if contentMap != nil {
		diskBytes += contentMap.Size()
	}
	e.indexDisk.Store(diskBytes)

	var nameTGView *MappedTrigramView
	if nameIndex != nil {
		nameTGView = nameIndex.Trigrams()
	}
	snap := &Snapshot{
		Generation:         manifest.Generation,
		PolicyRevision:     e.policyRevision,
		ContentEpoch:       e.contentEpoch,
		NameIndex:          nameIndex,
		NameTrigrams:       nameTGView,
		ContentDocs:        contentRecs,
		ContentTrigrams:    contentView,
		ContentShardFile:   manifest.ContentShardFile,
		ContentShardSHA256: manifest.ContentShardSHA256,
		contentMap:         contentMap,
		diskBytes:          diskBytes,
		activeCancel:       make(map[uint64]func()),
	}
	snap.refs.Store(1)
	e.snapMu.Lock()
	e.currentSnap = snap
	e.snapMu.Unlock()

	// Mark every configured source already represented in the valid cached DZN2 shard as IMMEDIATELY
	// Ready (0ms startup, zero full rescan on restart! v0.1.6).
	if nameIndex != nil && manifest.Generation > 0 {
		shardSources := make(map[string]struct{}, len(nameIndex.Sources()))
		for _, sid := range nameIndex.Sources() {
			shardSources[sid] = struct{}{}
		}
		extractedBySrc := make(map[string]int64)
		e.mu.Lock()
		for _, doc := range e.contentDocs {
			if doc.Status == model.ContentStatusIndexed || doc.Status == model.ContentStatusTruncated {
				for _, sid := range doc.FileRef.SourceMemberships {
					extractedBySrc[sid]++
				}
			}
		}
		for id, sr := range e.sources {
			if sr.status.State == model.SourceStatePaused || sr.status.State == model.SourceStateCorrupt {
				continue
			}
			_, inShard := shardSources[id]
			if inShard || sr.lastReadyUnix > 0 {
				sr.hasDiskCache = true
				sr.status.Generation = manifest.Generation
				sr.status.State = model.SourceStateReady
				sr.status.Stage = model.IndexStageReady
				sr.status.Reason = ""
				sr.status.ErrorCode = ""
				if cachedCnt := e.countEntriesForSourceLocked(id); cachedCnt > 0 {
					sr.status.Counts.Indexed = cachedCnt
				}
				sr.status.Counts.Extracted = extractedBySrc[id]
				sr.status.Coverage = model.Coverage{
					Complete: true,
					State:    model.CoverageComplete,
				}
				if sr.lastReadyUnix > 0 {
					t := time.Unix(sr.lastReadyUnix, 0).UTC()
					sr.status.LastSyncTime = &t
					sr.status.CheckpointTime = &t
				}
			}
		}
		e.mu.Unlock()
	}
	return nil
}

func (e *Engine) stateFilePath() string {
	return filepath.Join(e.stateDir, "engine_state.json")
}

func (e *Engine) loadState() error {
	b, err := os.ReadFile(e.stateFilePath())
	if err != nil {
		return err
	}
	var ps persistedEngineState
	if err := json.Unmarshal(b, &ps); err != nil {
		return err
	}
	if ps.SchemaVersion > model.ConfigSchemaVersion {
		return fmt.Errorf("engine state schema version %d is newer than supported %d", ps.SchemaVersion, model.ConfigSchemaVersion)
	}
	e.policyRevision = ps.PolicyRevision
	e.contentEpoch = ps.ContentEpoch
	e.nextIncarnation = ps.NextIncarnation
	if ps.GlobalNameExcludeGlobs != nil {
		e.globalNameExcludeGlobs = ps.GlobalNameExcludeGlobs
	}
	if ps.GlobalContentExcludeGlobs != nil {
		e.globalContentExcludeGlobs = ps.GlobalContentExcludeGlobs
	}
	if ps.ContentDiskBudgetBytes > 0 {
		e.limits.ContentDiskBudgetBytes = ps.ContentDiskBudgetBytes
	}
	if ps.MaxExtractWorkers >= 1 && ps.MaxExtractWorkers <= 2 {
		e.limits.MaxExtractWorkers = ps.MaxExtractWorkers
	}
	for _, src := range ps.Sources {
		sr := &sourceRuntime{
			source: src,
			status: model.IndexStatus{
				SourceID:       src.SourceID,
				Incarnation:    src.Incarnation,
				State:          model.SourceStateCatchingUp,
				Mode:           src.Mode,
				RequestedMode:  src.Mode,
				PolicyRevision: src.PolicyRevision,
				ContentEpoch:   src.ContentEpoch,
			},
			dirtySubtrees: make(map[string]struct{}),
			dirtyPaths:    make(map[string]struct{}),
		}
		if ps.SourceRuntimes != nil {
			if rt, ok := ps.SourceRuntimes[src.SourceID]; ok {
				if rt.LastMode != "" {
					sr.status.Mode = rt.LastMode
				}
				sr.status.Counts.Indexed = rt.LastIndexedCount
				sr.lastReadyUnix = rt.LastReadyUnix
				if rt.NTFSCheckpoint != nil {
					cp := *rt.NTFSCheckpoint
					sr.ntfsCheckpoint = &cp
				}
			}
		}
		e.sources[src.SourceID] = sr
	}
	return nil
}

func (e *Engine) saveStateLocked() error {
	runtimes := make(map[string]persistedSourceRuntime, len(e.sources))
	for id, sr := range e.sources {
		rt := persistedSourceRuntime{
			SourceID:         id,
			LastMode:         sr.status.Mode,
			LastIndexedCount: sr.status.Counts.Indexed,
			LastReadyUnix:    sr.lastReadyUnix,
		}
		if sr.ntfsCheckpoint != nil {
			cp := *sr.ntfsCheckpoint
			rt.NTFSCheckpoint = &cp
		}
		runtimes[id] = rt
	}
	ps := persistedEngineState{
		SchemaVersion:             model.ConfigSchemaVersion,
		PolicyRevision:            e.policyRevision,
		ContentEpoch:              e.contentEpoch,
		NextIncarnation:           e.nextIncarnation,
		Sources:                   e.sourceSliceLocked(),
		SourceRuntimes:            runtimes,
		GlobalNameExcludeGlobs:    e.globalNameExcludeGlobs,
		GlobalContentExcludeGlobs: e.globalContentExcludeGlobs,
		ContentDiskBudgetBytes:    e.limits.ContentDiskBudgetBytes,
		MaxExtractWorkers:         e.limits.MaxExtractWorkers,
	}
	b, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(e.stateDir, TempFilePrefix+"state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	finalPath := e.stateFilePath()
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(finalPath)
		if err2 := os.Rename(tmpPath, finalPath); err2 != nil {
			return err2
		}
	}
	cleanup = false
	return nil
}

func (e *Engine) acquireCurrentSnapshot(cancelFn func()) (*Snapshot, uint64) {
	e.snapMu.RLock()
	snap := e.currentSnap
	if snap == nil {
		e.snapMu.RUnlock()
		return nil, 0
	}
	rid, ok := snap.Acquire(cancelFn)
	e.snapMu.RUnlock()
	if !ok {
		return nil, 0
	}
	return snap, rid
}

// ActiveSnapshotReaders returns active query reader counts for current and old snapshots (for AC-QRY-08 tests).
func (e *Engine) ActiveSnapshotReaders() (currentReaders, oldReaders int) {
	e.snapMu.RLock()
	defer e.snapMu.RUnlock()
	if e.currentSnap != nil {
		currentReaders = e.currentSnap.ActiveReaders()
	}
	if e.oldSnap != nil {
		oldReaders = e.oldSnap.ActiveReaders()
	}
	return currentReaders, oldReaders
}

// TrimMemory releases idle query/snippet caches, idle transient working maps, Go heap pages,
// and requests an OS working-set trim (v0.1.2 Low-Memory Mode).
func (e *Engine) TrimMemory(ctx context.Context) (*protocol.MemoryTrimResult, error) {
	return e.TrimMemoryWithParams(ctx, protocol.MemoryTrimParams{
		ClearCaches:    true,
		TrimWorkingSet: true,
	})
}

// TrimMemoryWithParams executes a selective or full memory trim and returns before/after memory stats.
func (e *Engine) TrimMemoryWithParams(ctx context.Context, p protocol.MemoryTrimParams) (*protocol.MemoryTrimResult, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if e.closed.Load() {
		return nil, model.NewError(model.ErrBackendUnavailable, "engine is closed")
	}

	clearCaches := p.ClearCaches
	trimWorkingSet := p.TrimWorkingSet
	if !clearCaches && !trimWorkingSet {
		clearCaches = true
		trimWorkingSet = true
	}

	before := captureProcessMemorySnapshot()
	cachesCleared := 0

	if clearCaches {
		if e.nameQueryCache != nil {
			cachesCleared += e.nameQueryCache.Len()
			e.nameQueryCache.Clear()
		}
		if e.snippetCache != nil {
			cachesCleared += e.snippetCache.Len()
			e.snippetCache.Clear()
		}

		// Safely drop idle read-only hydrated e.entries ONLY if no uncommitted mutations exist.
		e.mu.Lock()
		if e.entries != nil && e.entriesDirtySeq == e.publishedEntriesSeq {
			e.entries = nil
		}
		e.mu.Unlock()

		// Safely drop retired old snapshot reference ONLY if zero active readers remain.
		e.snapMu.Lock()
		if e.oldSnap != nil && e.oldSnap.ActiveReaders() == 0 {
			e.oldSnap.Retire()
			e.oldSnap = nil
		}
		e.snapMu.Unlock()

		// Release grown bucket arrays on empty delta overlay maps.
		e.deltaMu.Lock()
		if len(e.delta.upserts) == 0 && len(e.delta.maskedDocIDs) == 0 && len(e.delta.deletedPaths) == 0 {
			e.delta.maskedDocIDs = make(map[uint32]struct{})
			e.delta.upserts = make(map[string]*IndexedEntry)
			e.delta.deletedPaths = make(map[string]deletedPathInfo)
		}
		e.deltaMu.Unlock()

		// Close idle extractor workers when no content extraction work is queued or running
		// (ExtractorPoolAdapter transparently re-opens on demand when new extraction arrives; v0.1.5).
		e.taskMu.Lock()
		extractorIdle := !e.contentBusy && len(e.taskOrder) == 0
		e.taskMu.Unlock()
		if extractorIdle && e.extractor != nil {
			_ = e.extractor.Close()
		}
	}

	// Two full GC cycles + FreeOSMemory force Go's scavenger to MEM_DECOMMIT freed arenas on Windows
	// so BOTH GoHeap/Private Bytes AND OS Working Set measurably drop (v0.1.5/v0.1.6).
	if e.inFlightScans.Load() == 0 {
		e.applyIdleGCMode()
	}
	runtime.GC()
	runtime.GC()
	debug.FreeOSMemory()

	workingSetTrimmed := false
	if trimWorkingSet {
		if err := platform.TrimProcessWorkingSet(); err == nil {
			workingSetTrimmed = true
		}
	}

	after := captureProcessMemorySnapshot()
	return &protocol.MemoryTrimResult{
		Before:            before,
		After:             after,
		CachesCleared:     cachesCleared,
		WorkingSetTrimmed: workingSetTrimmed,
	}, nil
}

func captureProcessMemorySnapshot() protocol.MemorySnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	ps := platform.ProcessMemoryStats()
	return protocol.MemorySnapshot{
		PrivateBytes:    ps.PrivateBytes,
		WorkingSetBytes: ps.WorkingSetBytes,
		GoHeapBytes:     ms.HeapAlloc,
	}
}

func containsString(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func removeString(s []string, v string) []string {
	out := make([]string, 0, len(s))
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func unionStrings(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, x := range b {
		if !containsString(out, x) {
			out = append(out, x)
		}
	}
	return out
}
