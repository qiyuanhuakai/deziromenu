package appcore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/mcpactivity"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func (c *Core) spawnBackendHandshake() {
	if c.engine == nil {
		return
	}
	ctx := c.loopCtx
	go func() {
		hCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		hello, err := c.engine.Hello(hCtx)
		if err != nil {
			c.emitInternal(internalEvent{kind: evBackendDisconnected, err: err})
			return
		}
		c.emitInternal(internalEvent{kind: evBackendConnected, hello: hello})
	}()
}

func (c *Core) handleBackendConnectedLocked(ev internalEvent) {
	if ev.hello == nil {
		return
	}
	reconnected := c.backendInstanceID != "" && c.backendInstanceID != ev.hello.InstanceID
	c.backendInstanceID = ev.hello.InstanceID
	c.lastEventSeq = ev.hello.EventSeq
	c.reconnectAttempt = 0
	c.reconnectAfter = nil
	c.reconnectOnShow = false

	c.vm.BackendConnected = true
	if c.panelHidden {
		c.scheduleIdleReleaseLocked()
	}
	c.vm.BackendOwnerMode = ev.hello.OwnerMode
	ver := ev.hello.Version
	c.vm.BackendVersion = &ver
	engCap := ev.hello.Capabilities
	c.vm.Capabilities.Engine = &engCap
	c.vm.NTFSHelper = cloneNTFSHelperInfo(engCap.NTFSHelper, engCap.NTFSAccelerationAvailable, engCap.Platform)
	c.vm.IndexStatuses = append([]model.IndexStatus(nil), ev.hello.Sources...)
	c.refreshSourceModeViewsLocked()
	c.refreshContentCoverageSummaryLocked()
	c.refreshIndexingProgressLocked()
	c.refreshStatusBannerLocked()

	// Fetch full sources list & start event stream subscription.
	c.spawnSourcesRefresh()
	c.startEventSubscriptionLocked()

	// Spec §13.4: On backend restart/reconnect, resubmit the active query cleanly!
	if !c.panelHidden && c.vm.Surface == model.SurfaceSearch && (reconnected || (!c.vm.IsEmptyInput && c.vm.Scope != model.ScopeApps)) {
		c.recomputeQueryLocked()
	}
}

func (c *Core) handleBackendDisconnectedLocked(err error) {
	c.sourceRefreshID.Add(1)
	c.vm.BackendConnected = false
	c.cancelIdleReleaseLocked()
	c.recordErrorLocked(model.ErrBackendUnavailable)
	if c.subCancel != nil {
		c.subCancel()
		c.subCancel = nil
	}
	if c.scanPollCancel != nil {
		c.scanPollCancel()
		c.scanPollCancel = nil
	}
	// Spec v0.1.2: Do NOT spam top-of-window banners on startup/transient disconnect;
	// keep status visible inside Settings & Diagnostics while app launchpad remains 100% usable.
	c.vm.Banner = nil

	// Bounded exponential backoff reconnect (1s -> 2s -> 4s -> 8s -> max 30s, Spec §13.4).
	if c.opts.DisableReconnectLoop || c.engine == nil {
		return
	}
	if c.panelHidden {
		c.reconnectOnShow = true
		return
	}
	delay := time.Second << min(c.reconnectAttempt, 5)
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	c.reconnectAttempt++
	// Select the deadline on the owner goroutine. Losing the connection
	// and then hiding the panel cannot leave a racing callback behind.
	c.reconnectAfter = time.After(delay)
}

func (c *Core) setPanelHiddenLocked(hidden bool) {
	c.panelHidden = hidden
	if hidden {
		c.appRefreshAfter = nil
		if c.reconnectAfter != nil {
			c.reconnectAfter = nil
			c.reconnectOnShow = true
		}
	} else {
		c.refreshAppsIfNeededLocked()
		if c.reconnectOnShow {
			c.reconnectOnShow = false
			c.reconnectAttempt = 0
			c.spawnBackendHandshake()
		}
	}
	c.syncScanProgressPollerLocked()
}

func (c *Core) startEventSubscriptionLocked() {
	if c.engine == nil {
		return
	}
	if c.subCancel != nil {
		c.subCancel()
	}
	subCtx, cancel := context.WithCancel(c.loopCtx)
	c.subCancel = cancel
	lastSeq := c.lastEventSeq

	go func() {
		res, err := c.engine.Subscribe(subCtx, lastSeq, func(f protocol.Frame) {
			cp := f
			c.emitInternal(internalEvent{
				kind:          evBackendEvent,
				protocolFrame: &cp,
			})
		})
		if err != nil && subCtx.Err() == nil {
			c.emitInternal(internalEvent{kind: evBackendDisconnected, err: err})
			return
		}
		if res != nil && (res.ResyncRequired || res.CurrentSeq > lastSeq) {
			c.spawnSourcesRefresh()
		}
		// Subscribe returns an acknowledgement, not EOF. Keep the hook
		// alive for this connection and re-handshake only on disconnect.
		if res != nil && res.Disconnected != nil {
			select {
			case <-subCtx.Done():
				return
			case <-res.Disconnected:
				if subCtx.Err() == nil {
					c.emitInternal(internalEvent{kind: evBackendDisconnected})
				}
			}
		}
	}()
}

func (c *Core) spawnSourcesRefresh() {
	if c.engine == nil {
		return
	}
	seq := c.sourceRefreshID.Add(1)
	ctx := c.loopCtx
	go func() {
		rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, err := c.engine.SourcesList(rCtx)
		c.emitInternal(internalEvent{
			kind:            evBackendSourcesLoaded,
			sourcesRes:      res,
			sourceRequestID: seq,
			err:             err,
		})
	}()
}

func (c *Core) handleBackendSourcesLoadedLocked(ev internalEvent) bool {
	// Concurrent list refreshes can finish out of order after a settings edit.
	if ev.sourceRequestID != 0 && ev.sourceRequestID != c.sourceRefreshID.Load() {
		return false
	}
	if ev.err != nil {
		c.recordErrorLocked(model.ErrBackendUnavailable)
		return false
	}
	prevBanner := c.vm.Banner
	prevContentCfg := c.vm.ContentConfigured
	wasBuilding := c.buildingForSearchLocked()
	if ev.sourcesRes != nil {
		if ev.sourcesRes.EventSeq != 0 && ev.sourcesRes.EventSeq < c.lastEventSeq {
			c.spawnSourcesRefresh()
			return false
		}
		c.vm.Sources = append([]model.Source(nil), ev.sourcesRes.Sources...)
		c.vm.IndexStatuses = append([]model.IndexStatus(nil), ev.sourcesRes.Statuses...)
	}
	if ev.statusesRes != nil {
		// A poll is a snapshot, not an acknowledgement of queued events.
		if seq := ev.statusesRes.EventSeq; seq != 0 && seq < c.lastEventSeq {
			return false
		}
		c.vm.IndexStatuses = append([]model.IndexStatus(nil), ev.statusesRes.Statuses...)
	}
	c.refreshSourceModeViewsLocked()
	c.refreshContentCoverageSummaryLocked()
	c.refreshIndexingProgressLocked()
	c.refreshStatusBannerLocked()
	c.checkModifiedLocked()
	if ev.sourcesRes != nil && !c.panelHidden && c.vm.Directory != "" && c.vm.DirectoryState != LocationConflict && c.directoryCoverageLocked() != c.vm.DirectoryState {
		c.recomputeQueryLocked()
		return true
	}
	if c.refreshProvisionalSearchLocked(wasBuilding) {
		return true
	}
	// Pure 500ms status poller updates (statusesRes only, no source-list mutation, no banner/content-config change)
	// are telemetry-only so open dropdowns and menus never rebuild (v0.1.6).
	if ev.sourcesRes == nil && ev.statusesRes != nil &&
		bannerEqual(prevBanner, c.vm.Banner) && prevContentCfg == c.vm.ContentConfigured {
		return false
	}
	return true
}

// Do not block startup, login, hotkeys or the first frame on IPC or UAC.
// A hidden launch only probes after the user opens a panel. A pending
// prompt can be dismissed without changing any index selection.
func (c *Core) probeNTFSOnShowLocked() {
	probe := c.opts.NeedsNTFSConsent
	if probe == nil || c.ntfsProbing || c.ntfsOffered || c.ntfsPollCancel != nil {
		return
	}
	c.ntfsProbing = true
	ctx, cancel := context.WithTimeout(c.loopCtx, 3*time.Second)
	go func() {
		defer cancel()
		c.emitInternal(internalEvent{kind: evNTFSProbed, needsNTFS: probe(ctx)})
	}()
}

func (c *Core) handleProtocolEventLocked(f *protocol.Frame) bool {
	if f == nil {
		return false
	}
	// Spec §13.4: Detect event sequence gaps and fetch a full state snapshot on missed events!
	if f.Seq > 0 {
		if c.lastEventSeq > 0 && f.Seq > c.lastEventSeq+1 {
			c.lastEventSeq = f.Seq
			c.spawnSourcesRefresh()
		} else if f.Seq > c.lastEventSeq {
			c.lastEventSeq = f.Seq
		}
	}

	switch f.Event {
	case protocol.EventIndexStatus:
		var st model.IndexStatus
		if err := f.UnmarshalPayload(&st); err == nil && st.SourceID != "" {
			prevBanner := c.vm.Banner
			prevContentCfg := c.vm.ContentConfigured
			wasBuilding := c.buildingForSearchLocked()
			c.upsertIndexStatusLocked(st)
			if st.State == model.SourceStateReady {
				c.checkModifiedLocked()
			}
			c.refreshSourceModeViewsLocked()
			c.refreshContentCoverageSummaryLocked()
			c.refreshIndexingProgressLocked()
			c.refreshStatusBannerLocked()
			if st.State == model.SourceStateReady && c.refreshProvisionalSearchLocked(wasBuilding) {
				return true
			}
			// Live scan/commit/content-extract ticks are telemetry-only unless Banner or ContentConfigured changed (v0.1.6).
			return !bannerEqual(prevBanner, c.vm.Banner) || prevContentCfg != c.vm.ContentConfigured
		}
		return false
	case protocol.EventSourceChanged:
		// A paused or removed root must disappear from the home page too.
		if len(c.modifiedFiles) > 0 {
			c.modifiedFiles = nil
			c.modifiedReadAt = time.Time{}
			if c.vm.ShowingModified {
				c.vm.FlatResults = nil
				c.vm.ShowingModified = false
			}
		}
		c.spawnSourcesRefresh()
		c.spawnDiagnosticsRefresh(false)
		return false
	case protocol.EventJobProgress:
		var prog protocol.JobProgressEvent
		if err := f.UnmarshalPayload(&prog); err == nil && prog.SourceID != "" {
			for i := range c.vm.IndexStatuses {
				if c.vm.IndexStatuses[i].SourceID == prog.SourceID {
					c.vm.IndexStatuses[i].Counts = prog.Counts
					break
				}
			}
			c.refreshContentCoverageSummaryLocked()
			c.refreshIndexingProgressLocked()
		}
		return false
	case protocol.EventDaemonStopping:
		var stopEv protocol.DaemonStoppingEvent
		_ = f.UnmarshalPayload(&stopEv)
		c.handleBackendDisconnectedLocked(model.NewError(model.ErrOwnerExit, "engine daemon stopping"))
		return true
	}
	return false
}

func (c *Core) buildingForSearchLocked() bool {
	switch c.vm.Scope {
	case model.ScopeApps:
		return false
	case model.ScopeContent:
		return c.vm.ContentIndexingActive || c.vm.IndexingActive
	default:
		return c.vm.IndexingActive
	}
}

// The last relevant commit can arrive via a service event or a progress
// poll. Only refresh a visible provisional query once on that transition.
func (c *Core) refreshProvisionalSearchLocked(wasBuilding bool) bool {
	if !wasBuilding || c.buildingForSearchLocked() || c.panelHidden ||
		c.vm.Surface != model.SurfaceSearch || c.vm.IsEmptyInput || !c.vm.BackendConnected ||
		!(c.vm.Coverage.Building || c.vm.LoadingFiles || c.vm.LoadingContent) {
		return false
	}
	c.recomputeQueryLocked()
	return true
}

func bannerEqual(a, b *BannerMessage) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func (c *Core) upsertIndexStatusLocked(st model.IndexStatus) {
	for i := range c.vm.IndexStatuses {
		if c.vm.IndexStatuses[i].SourceID == st.SourceID {
			c.vm.IndexStatuses[i] = st
			return
		}
	}
	c.vm.IndexStatuses = append(c.vm.IndexStatuses, st)
}

// refreshStatusBannerLocked surfaces ONLY genuine critical actionable errors in the top banner (v0.1.2).
// Routine states (scanning, rebuilding, catching up, offline, degraded, external daemon, NTFS helper absent)
// are shown cleanly inside Settings & Diagnostics without cluttering the main window.
func (c *Core) refreshStatusBannerLocked() {
	if !c.vm.BackendConnected && c.engine != nil {
		c.vm.Banner = nil
		return
	}
	for _, st := range c.vm.IndexStatuses {
		switch st.State {
		case model.SourceStateCorrupt:
			c.vm.Banner = &BannerMessage{
				Severity:    "error",
				Code:        model.ErrIndexCorrupt,
				Title:       i18n.T(c.vm.ActiveLocale, "settings.indexing.rebuild"),
				Message:     st.Reason,
				ActionLabel: i18n.T(c.vm.ActiveLocale, "settings.indexing.rebuild"),
				SourceID:    st.SourceID,
			}
			return
		case model.SourceStatePermissionDenied:
			c.vm.Banner = &BannerMessage{
				Severity:    "error",
				Code:        model.ErrPermissionDenied,
				Title:       i18n.T(c.vm.ActiveLocale, "error.permission_denied"),
				Message:     st.Reason,
				ActionLabel: i18n.T(c.vm.ActiveLocale, "action.retry_source"),
				ActionKind:  model.ActionRetrySource,
				SourceID:    st.SourceID,
			}
			return
		case model.SourceStateError:
			c.vm.Banner = &BannerMessage{
				Severity: "error",
				Code:     st.ErrorCode,
				Title:    i18n.T(c.vm.ActiveLocale, "settings.indexing.sources"),
				Message:  st.Reason,
				SourceID: st.SourceID,
			}
			return
		}
	}
	c.vm.Banner = nil
}

// NTFSProgressText describes a published snapshot while SeekFS brings the
// journal up to date. A content stage may be active at the same time.
func NTFSProgressText(loc i18n.Localizer, st model.IndexStatus, label string) string {
	if st.Mode != model.SourceModeNTFSAccelerated || st.Counts.Indexed < 1 {
		return ""
	}
	switch st.State {
	case model.SourceStateRebuilding:
		return loc.Tf("scan.progress.ntfs_rebuilding", label, st.Counts.Scanned)
	case model.SourceStateCatchingUp:
		return loc.Tf("scan.progress.ntfs_replaying", label)
	}
	return ""
}

// refreshIndexingProgressLocked updates live indexing progress fields and localized scan summary text on ViewModel (v0.1.4).
func (c *Core) refreshIndexingProgressLocked() {
	labelByID := make(map[string]string, len(c.vm.Sources))
	modeByID := make(map[string]model.SourceMode, len(c.vm.Sources))
	for _, src := range c.vm.Sources {
		lbl := src.DisplayName
		if lbl == "" {
			lbl = src.NativeRoot
		}
		labelByID[src.SourceID] = lbl
		modeByID[src.SourceID] = src.Mode
	}
	effectiveByID := make(map[string]model.SourceMode, len(c.vm.SourceModeViews))
	for _, sm := range c.vm.SourceModeViews {
		effectiveByID[sm.SourceID] = sm.EffectiveMode
	}

	resolveMode := func(st model.IndexStatus) model.SourceMode {
		if st.Mode != "" && st.Mode != model.SourceModeAuto {
			return st.Mode
		}
		if eff, ok := effectiveByID[st.SourceID]; ok && eff != "" && eff != model.SourceModeAuto {
			return eff
		}
		if m, ok := modeByID[st.SourceID]; ok && m != "" && m != model.SourceModeAuto {
			return m
		}
		return model.SourceModeDirectoryWalk
	}
	resolveLabel := func(sourceID string) string {
		if lbl := labelByID[sourceID]; lbl != "" {
			return lbl
		}
		return sourceID
	}
	localizedMode := func(locale model.Language, m model.SourceMode) string {
		if m == model.SourceModeNTFSAccelerated {
			return i18n.T(locale, "scan.progress.mode.ntfs")
		}
		return i18n.T(locale, "scan.progress.mode.walk")
	}

	locale := c.vm.ActiveLocale
	active := false
	var ntfsProgress string
	committing := false
	activeLabel := ""
	var activeMode model.SourceMode
	var scanned int64

	var problemLabel, problemKey string
	pausedLabel := ""
	readyLabel := ""
	var readyMode model.SourceMode
	var readyCount int64

	// Content extraction telemetry (v0.1.6 addendum #221).
	var contentFailed bool
	var contentExtracted int64
	var contentPending int64
	contentStageActive, contentCommitting, contentLoading, contentDormant := false, false, false, false

	for _, st := range c.vm.IndexStatuses {
		contentFailed = contentFailed || st.ContentError != ""
		contentDormant = contentDormant || st.ContentDormant
		contentLoading = contentLoading || st.Stage == model.IndexStageLoadingContent
		contentExtracted += st.Counts.Extracted
		contentPending += st.Counts.PendingExtract
		if st.Stage == model.IndexStageExtracting {
			contentStageActive = true
		}
		if st.Stage == model.IndexStageCommitting && st.State == model.SourceStateReady {
			contentCommitting = true
		}

		switch st.State {
		case model.SourceStateScanning, model.SourceStateRebuilding, model.SourceStateCatchingUp:
			active = true
			if st.Stage == model.IndexStageCommitting {
				committing = true
			}
			if activeLabel == "" {
				activeLabel = resolveLabel(st.SourceID)
				activeMode = resolveMode(st)
				ntfsProgress = NTFSProgressText(i18n.New(locale, ""), st, activeLabel)
			}
			n := st.Counts.Scanned
			if st.Counts.Indexed > n && st.State != model.SourceStateRebuilding {
				n = st.Counts.Indexed
			}
			scanned += n
		case model.SourceStateOffline, model.SourceStatePermissionDenied, model.SourceStateError, model.SourceStateCorrupt, model.SourceStateDegraded:
			if problemLabel == "" {
				problemLabel = resolveLabel(st.SourceID)
				problemKey = "scan.progress.problem"
				switch {
				case st.State == model.SourceStatePermissionDenied || st.ErrorCode == model.ErrPermissionDenied:
					problemKey = "scan.progress.permission"
				case st.State == model.SourceStateOffline || st.ErrorCode == model.ErrSourceOffline:
					problemKey = "scan.progress.offline"
				}
			}
		case model.SourceStatePaused:
			if pausedLabel == "" {
				pausedLabel = resolveLabel(st.SourceID)
			}
		case model.SourceStateReady:
			if readyLabel == "" {
				readyLabel = resolveLabel(st.SourceID)
				readyMode = resolveMode(st)
			}
			n := st.Counts.Indexed
			if n == 0 {
				n = st.Counts.Scanned
			}
			readyCount += n
		}
	}

	// Update live content extraction progress fields (v0.1.6).
	if contentPending > 0 || contentStageActive {
		c.vm.ContentIndexingActive = true
		c.vm.ContentExtractedCount = contentExtracted
		c.vm.ContentPendingCount = contentPending
		c.vm.ContentIndexingStage = model.IndexStageExtracting
		c.vm.ContentProgressText = i18n.Tf(locale, "scan.progress.content_extracting", contentExtracted, contentPending)
	} else if contentCommitting {
		c.vm.ContentIndexingActive = true
		c.vm.ContentExtractedCount = contentExtracted
		c.vm.ContentPendingCount = 0
		c.vm.ContentIndexingStage = model.IndexStageCommitting
		c.vm.ContentProgressText = i18n.Tf(locale, "scan.progress.content_committing", contentExtracted)
	} else if contentFailed {
		c.vm.ContentIndexingActive = false
		c.vm.ContentExtractedCount, c.vm.ContentPendingCount = contentExtracted, 0
		c.vm.ContentIndexingStage = "error"
		c.vm.ContentProgressText = i18n.T(locale, "scan.progress.content_problem")
	} else if contentDormant {
		c.vm.ContentIndexingActive = false
		c.vm.ContentExtractedCount, c.vm.ContentPendingCount = contentExtracted, 0
		c.vm.ContentIndexingStage = "dormant"
		c.vm.ContentProgressText = i18n.T(locale, "scan.progress.content_dormant")
	} else if contentLoading || c.vm.ContentConfigured && contentExtracted == 0 && (active || len(c.vm.IndexStatuses) == 0) {
		c.vm.ContentIndexingActive = active || contentLoading
		c.vm.ContentExtractedCount, c.vm.ContentPendingCount = contentExtracted, 0
		c.vm.ContentIndexingStage = model.IndexStageLoadingContent
		c.vm.ContentProgressText = i18n.T(locale, "scan.progress.content_loading")
	} else if contentExtracted > 0 || c.vm.ContentConfigured && readyLabel != "" {
		c.vm.ContentIndexingActive = false
		c.vm.ContentExtractedCount = contentExtracted
		c.vm.ContentPendingCount = 0
		c.vm.ContentIndexingStage = model.IndexStageReady
		c.vm.ContentProgressText = i18n.Tf(locale, "scan.progress.content_ready", contentExtracted)
	} else {
		c.vm.ContentIndexingActive = false
		c.vm.ContentExtractedCount = 0
		c.vm.ContentPendingCount = 0
		c.vm.ContentIndexingStage = ""
		c.vm.ContentProgressText = ""
	}

	c.vm.IndexingActive = active
	if active {
		c.vm.IndexingSourceLabel = activeLabel
		c.vm.IndexingScannedCount = scanned
		c.vm.IndexingMode = activeMode
		if committing {
			c.vm.IndexingStage = model.IndexStageCommitting
			c.vm.IndexingSummaryText = i18n.Tf(locale, "scan.progress.committing", activeLabel, scanned)
		} else if ntfsProgress != "" {
			c.vm.IndexingStage = model.IndexStageScanning
			c.vm.IndexingSummaryText = ntfsProgress
		} else {
			c.vm.IndexingStage = model.IndexStageScanning
			c.vm.IndexingSummaryText = i18n.Tf(locale, "scan.progress.scanning", activeLabel, scanned, localizedMode(locale, activeMode))
		}
		c.syncScanProgressPollerLocked()
		return
	}
	if problemLabel != "" {
		c.vm.IndexingStage = "error"
		c.vm.IndexingSourceLabel = problemLabel
		c.vm.IndexingScannedCount = 0
		c.vm.IndexingMode = ""
		c.vm.IndexingSummaryText = i18n.Tf(locale, problemKey, problemLabel)
		c.syncScanProgressPollerLocked()
		return
	}
	if pausedLabel != "" {
		c.vm.IndexingStage = "paused"
		c.vm.IndexingSourceLabel = pausedLabel
		c.vm.IndexingScannedCount = 0
		c.vm.IndexingMode = ""
		c.vm.IndexingSummaryText = i18n.Tf(locale, "scan.progress.paused", pausedLabel)
		c.syncScanProgressPollerLocked()
		return
	}
	if readyLabel != "" {
		c.vm.IndexingStage = model.IndexStageReady
		c.vm.IndexingSourceLabel = readyLabel
		c.vm.IndexingScannedCount = readyCount
		c.vm.IndexingMode = readyMode
		if readyCount == 0 {
			c.vm.IndexingSummaryText = i18n.Tf(locale, "scan.progress.no_count", readyLabel)
		} else {
			c.vm.IndexingSummaryText = i18n.Tf(locale, "scan.progress.ready", readyLabel, readyCount, localizedMode(locale, readyMode))
		}
		c.syncScanProgressPollerLocked()
		return
	}
	c.vm.IndexingStage = ""
	c.vm.IndexingSourceLabel = ""
	c.vm.IndexingScannedCount = 0
	c.vm.IndexingMode = ""
	c.vm.IndexingSummaryText = ""
	c.syncScanProgressPollerLocked()
}

// syncScanProgressPollerLocked runs a lightweight 500ms IndexStatus poller ONLY while at least one source
// is actively Scanning/Rebuilding/CatchingUp or extracting content so live progress never stalls or misses ticks (v0.1.6).
func (c *Core) syncScanProgressPollerLocked() {
	needPoll := !c.panelHidden && (c.vm.IndexingActive || c.vm.ContentIndexingActive) && c.engine != nil && c.vm.BackendConnected && c.loopCtx != nil
	if caps := c.vm.Capabilities.Engine; caps != nil && caps.WatcherBackend == "seekfs service" {
		// The bridge publishes changed status on its own service events.
		needPoll = false
	}
	if !needPoll {
		if c.scanPollCancel != nil {
			c.scanPollCancel()
			c.scanPollCancel = nil
		}
		return
	}
	if c.scanPollCancel != nil {
		return
	}
	pollCtx, cancel := context.WithCancel(c.loopCtx)
	c.scanPollCancel = cancel
	eng := c.engine
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				sCtx, sCancel := context.WithTimeout(pollCtx, 2*time.Second)
				res, err := eng.IndexStatus(sCtx, "")
				sCancel()
				if err == nil && res != nil && pollCtx.Err() == nil {
					c.emitInternal(internalEvent{
						kind:        evBackendSourcesLoaded,
						statusesRes: res,
					})
				}
			}
		}
	}()
}

// Onboarding, Sources, Indexing, Content, Settings, Export/Import, Diagnostics handlers

func (c *Core) handleCompleteOnboardingLocked(in *OnboardingInput) error {
	c.config.SetupComplete = true
	if in != nil && in.Hotkey != "" {
		c.config.Startup.Hotkey = in.Hotkey
	}
	c.vm.Config = c.config
	c.vm.ActiveView = ViewLauncher
	c.persistConfigLocked()

	if in != nil && c.engine != nil && c.vm.BackendConnected {
		contentSet := make(map[string]bool, len(in.ContentRoots))
		for _, cr := range in.ContentRoots {
			contentSet[cr] = true
		}
		// Add selected filename roots (with content enabled if also chosen).
		added := make(map[string]bool)
		for _, nr := range in.NameRoots {
			if nr == "" || added[nr] {
				continue
			}
			added[nr] = true
			cp := model.DefaultContentPolicy()
			if contentSet[nr] {
				cp.Enabled = true
				if len(in.ContentFormatGroups) > 0 {
					cp.FormatGroups = append([]string(nil), in.ContentFormatGroups...)
				}
			}
			_ = c.handleAddSourceLocked(Action{
				NativeRoot:    nr,
				NamePolicy:    &model.NamePolicy{Enabled: true},
				ContentPolicy: &cp,
			})
		}
		// Any content-only root also creates its backing filename source (Spec TXT-001).
		for _, cr := range in.ContentRoots {
			if cr == "" || added[cr] {
				continue
			}
			added[cr] = true
			cp := model.DefaultContentPolicy()
			cp.Enabled = true
			if len(in.ContentFormatGroups) > 0 {
				cp.FormatGroups = append([]string(nil), in.ContentFormatGroups...)
			}
			_ = c.handleAddSourceLocked(Action{
				NativeRoot:    cr,
				NamePolicy:    &model.NamePolicy{Enabled: true},
				ContentPolicy: &cp,
			})
		}
	}
	return nil
}

func (c *Core) handleAddSourceLocked(a Action) error {
	if c.engine == nil || !c.vm.BackendConnected {
		err := model.NewError(model.ErrBackendUnavailable, "索引引擎未连接，无法添加搜索位置")
		c.setErrorToastLocked(err)
		return err
	}
	np := model.NamePolicy{Enabled: true}
	if a.NamePolicy != nil {
		np = *a.NamePolicy
	}
	cp := model.DefaultContentPolicy()
	if a.ContentPolicy != nil {
		cp = *a.ContentPolicy
	}
	mode := c.config.Indexing.DefaultMode
	if a.SourceMode != nil {
		if err := validateSourceMode(*a.SourceMode); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		mode = *a.SourceMode
	}
	params := protocol.SourcesAddParams{
		NativeRoot:    a.NativeRoot,
		DisplayName:   a.DisplayName,
		Mode:          mode,
		NamePolicy:    np,
		ContentPolicy: cp,
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := c.engine.SourcesAdd(rCtx, params)
		if err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "添加搜索位置失败: " + err.Error()})
			return
		}
		c.spawnSourcesRefresh()
		msg := "已添加搜索位置并开始后台索引"
		sev := "success"
		if res != nil && res.Status.FallbackReason != "" {
			msg = fmt.Sprintf("已添加搜索位置（已回退为普通目录扫描模式：%s）", res.Status.FallbackReason)
			sev = "warning"
		}
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: sev, toastMsg: msg})
	})
	return nil
}

func (c *Core) handleUpdateSourceLocked(a Action) error {
	if c.engine == nil || !c.vm.BackendConnected {
		return model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
	}
	if a.SourceMode != nil {
		if err := validateSourceMode(*a.SourceMode); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
	}
	params := protocol.SourcesUpdateParams{
		SourceID:      a.SourceID,
		Mode:          a.SourceMode,
		NamePolicy:    a.NamePolicy,
		ContentPolicy: a.ContentPolicy,
	}
	if a.DisplayName != "" {
		dn := a.DisplayName
		params.DisplayName = &dn
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := c.engine.SourcesUpdate(rCtx, params)
		if err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "更新搜索位置失败: " + err.Error()})
			return
		}
		c.spawnSourcesRefresh()
		if a.SourceMode != nil && res != nil {
			if res.Status.FallbackReason != "" {
				c.emitInternal(internalEvent{
					kind:          evToast,
					toastSeverity: "warning",
					toastMsg:      fmt.Sprintf("NTFS 加速不可用，保持普通目录扫描模式：%s", res.Status.FallbackReason),
				})
			} else if res.Status.State != model.SourceStateReady {
				c.emitInternal(internalEvent{kind: evToast, toastSeverity: "info", toastMsg: "已保存索引模式，正在更新索引状态"})
			} else if res.Status.Mode == model.SourceModeNTFSAccelerated {
				c.emitInternal(internalEvent{
					kind:          evToast,
					toastSeverity: "success",
					toastMsg:      "已切换为 NTFS 特权加速模式",
				})
			} else {
				c.emitInternal(internalEvent{
					kind:          evToast,
					toastSeverity: "success",
					toastMsg:      "已切换为普通目录扫描模式",
				})
			}
		}
	})
	return nil
}

func (c *Core) handleSetDefaultIndexModeLocked(mode *model.SourceMode) error {
	if mode == nil {
		return nil
	}
	if err := validateSourceMode(*mode); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	targetMode := *mode
	c.config.Indexing.DefaultMode = targetMode
	c.vm.Config = c.config
	c.persistConfigLocked()

	// This is the filename mode only. The actual effective mode and any
	// fallback always come from the engine, never from the user's request.
	if c.engine != nil && c.vm.BackendConnected {
		var ids []string
		for _, src := range c.vm.Sources {
			if src.NamePolicy.Enabled {
				ids = append(ids, src.SourceID)
			}
		}
		if len(ids) > 0 {
			c.enqueueIndexWriteLocked(func(ctx context.Context) {
				defer c.spawnSourcesRefresh()
				for _, sid := range ids {
					rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					_, err := c.engine.SourcesUpdate(rCtx, protocol.SourcesUpdateParams{SourceID: sid, Mode: &targetMode})
					cancel()
					if err != nil {
						c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: err.Error()})
					}
				}
			})
		}
	}
	return nil
}

func validateSourceMode(m model.SourceMode) error {
	switch m {
	case model.SourceModeAuto, model.SourceModeDirectoryWalk, model.SourceModeNTFSAccelerated:
		return nil
	default:
		return model.NewError(model.ErrInvalidQuery, fmt.Sprintf("invalid source mode %q", m))
	}
}

func (c *Core) refreshSourceModeViewsLocked() {
	statusByID := make(map[string]model.IndexStatus, len(c.vm.IndexStatuses))
	for _, st := range c.vm.IndexStatuses {
		statusByID[st.SourceID] = st
	}
	views := make([]SourceModeView, 0, len(c.vm.Sources))
	for _, src := range c.vm.Sources {
		var stPtr *model.IndexStatus
		if st, ok := statusByID[src.SourceID]; ok {
			cp := st
			stPtr = &cp
		}
		views = append(views, BuildSourceModeView(src, stPtr))
	}
	c.vm.SourceModeViews = views
}

// BuildSourceModeView builds a human-readable IDX-005 mode summary for Settings Group 1 & Diagnostics,
// explicitly distinguishing ordinary directory walk from NTFS privileged MFT/USN acceleration.
func BuildSourceModeView(src model.Source, st *model.IndexStatus) SourceModeView {
	requested := src.Mode
	if st != nil && st.RequestedMode != "" {
		requested = st.RequestedMode
	}
	if requested == "" {
		requested = model.SourceModeDirectoryWalk
	}

	effective := src.Mode
	if st != nil && st.Mode != "" {
		effective = st.Mode
	}
	if effective == "" || effective == model.SourceModeAuto {
		effective = model.SourceModeDirectoryWalk
	}

	fallbackReason := ""
	if st != nil {
		fallbackReason = st.FallbackReason
	}
	fallbackActive := fallbackReason != "" || (requested == model.SourceModeNTFSAccelerated && effective != model.SourceModeNTFSAccelerated)

	label := "普通目录扫描模式"
	perfNote := "使用当前用户权限逐级扫描目录；首次构建耗时随文件数增加，与 NTFS 特权 MFT 加速存在明显差异。"
	if effective == model.SourceModeNTFSAccelerated {
		label = "NTFS 特权加速模式"
		perfNote = "seekfs 读取 NTFS 元数据并跟踪文件变化。正文只在选定目录内以普通权限处理。"
	}

	return SourceModeView{
		SourceID:           src.SourceID,
		RequestedMode:      requested,
		EffectiveMode:      effective,
		EffectiveModeLabel: label,
		FallbackActive:     fallbackActive,
		FallbackReason:     fallbackReason,
		PerformanceNote:    perfNote,
	}
}

func cloneNTFSHelperInfo(in *model.NTFSHelperInfo, accelAvail bool, platform string) *model.NTFSHelperInfo {
	if in != nil {
		cp := *in
		if cp.ActiveMode == "" {
			if cp.Available {
				cp.ActiveMode = model.SourceModeNTFSAccelerated
			} else {
				cp.ActiveMode = model.SourceModeDirectoryWalk
			}
		}
		return &cp
	}
	info := &model.NTFSHelperInfo{
		Available:  accelAvail,
		ActiveMode: model.SourceModeDirectoryWalk,
	}
	if accelAvail {
		info.ActiveMode = model.SourceModeNTFSAccelerated
		info.ModeSummary = "NTFS 特权元数据 helper 可用"
	} else if platform != "" && platform != "windows" {
		info.FallbackReason = "NTFS 特权加速仅适用于 Windows NTFS 卷；当前平台使用普通目录扫描模式"
		info.ModeSummary = "普通目录扫描模式（非 Windows 平台）"
	} else {
		info.FallbackReason = "未检测到运行中的 NTFS 特权 helper，当前使用普通目录扫描模式"
		info.ModeSummary = "普通目录扫描模式（未启用 NTFS helper）"
	}
	return info
}

func (c *Core) handleRemoveSourceLocked(sourceID string) error {
	if c.engine == nil || !c.vm.BackendConnected {
		return model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := c.engine.SourcesRemove(rCtx, protocol.SourcesRemoveParams{SourceID: sourceID}); err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "移除搜索位置失败: " + err.Error()})
			return
		}
		c.spawnSourcesRefresh()
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "success", toastMsg: "已移除搜索位置（不会删除原始文件）"})
	})
	return nil
}

func (c *Core) handleIndexControlLocked(op, sourceID, scope string) error {
	if c.engine == nil || !c.vm.BackendConnected {
		return model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var err error
		switch op {
		case "pause":
			_, err = c.engine.IndexPause(rCtx, sourceID)
		case "resume":
			_, err = c.engine.IndexResume(rCtx, sourceID)
		case "rebuild":
			_, err = c.engine.IndexRebuild(rCtx, sourceID, scope)
		}
		if err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "索引操作失败: " + err.Error()})
			return
		}
		c.spawnSourcesRefresh()
	})
	return nil
}

func (c *Core) handleClearContentLocked(sourceID string) error {
	if c.engine == nil || !c.vm.BackendConnected {
		return model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := c.engine.ContentClear(rCtx, sourceID); err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "清除内容索引失败: " + err.Error()})
			return
		}
		c.spawnSourcesRefresh()
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "success", toastMsg: "已清除内容索引数据（文件名索引与源文件不受影响）"})
	})
	return nil
}

func (c *Core) handleUpdateAppearanceLocked(ap *persistence.AppearanceConfig) error {
	if ap == nil {
		return nil
	}
	nextCfg := c.config
	nextCfg.Appearance = *ap
	if nextCfg.Appearance.LowPerformance != c.config.Appearance.LowPerformance {
		nextCfg.PerformanceMode = model.PerformanceAdvanced
	}
	if err := nextCfg.Validate(); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.config = nextCfg
	c.vm.Config = c.config
	c.syncAppearanceViewLocked()
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetMaterialLocked(mat model.ThemeMaterial) error {
	if !mat.IsValid() {
		err := model.NewError(model.ErrInvalidQuery, fmt.Sprintf("invalid theme material %q", mat))
		c.setErrorToastLocked(err)
		return err
	}
	c.config.Appearance.Material = mat
	c.vm.Config = c.config
	c.vm.Material = mat
	c.vm.ResolvedMaterial = mat
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetOpacityLocked(opacity float64) error {
	if opacity < 0.00 {
		opacity = 0.00
	}
	if opacity > 1.00 {
		opacity = 1.00
	}
	c.config.Appearance.Opacity = opacity
	c.vm.Config = c.config
	c.vm.Opacity = opacity
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetLaunchpadIconSizeLocked(size int) error {
	if size < 28 {
		size = 28
	}
	if size > 64 {
		size = 64
	}
	c.config.Appearance.LaunchpadIconSize = size
	c.vm.Config = c.config
	c.vm.LaunchpadIconSize = size
	c.persistConfigLocked()
	c.spawnPrewarmAppIconsLocked()
	return nil
}

func (c *Core) handleSetFontFamilyLocked(family string) error {
	clean := strings.TrimSpace(family)
	c.config.Appearance.FontFamily = clean
	c.vm.Config = c.config
	c.vm.FontFamily = clean
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetLaunchpadLabelMaxCharsLocked(maxChars int) error {
	if maxChars < 6 {
		maxChars = 6
	}
	if maxChars > 28 {
		maxChars = 28
	}
	c.config.Appearance.LaunchpadLabelMaxChars = maxChars
	c.vm.Config = c.config
	c.vm.LaunchpadLabelMaxChars = maxChars
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetTaskbarResidentLocked(enabled bool) error {
	c.config.Startup.TaskbarResident = enabled
	c.vm.Config = c.config
	c.vm.TaskbarResident = enabled
	c.persistConfigLocked()
	return c.syncFloatingHotkeyLocked()
}

func (c *Core) handleSetTaskbarPositionLocked(pos string) error {
	norm := model.NormalizeTaskbarPosition(pos)
	c.config.Startup.TaskbarPosition = norm
	c.vm.Config = c.config
	c.vm.TaskbarPosition = norm
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetActionShortcutLocked(shortcutID string, binding *model.HotkeyBinding) error {
	id := strings.TrimSpace(shortcutID)
	defaults := model.DefaultActionShortcuts()
	if _, ok := defaults[id]; !ok {
		err := model.NewError(model.ErrInvalidQuery, fmt.Sprintf("unknown action shortcut %q", id))
		c.setErrorToastLocked(err)
		return err
	}
	if binding == nil {
		err := model.NewError(model.ErrInvalidQuery, "hotkey_binding is required")
		c.setErrorToastLocked(err)
		return err
	}
	b := *binding
	if b.Trigger == "" && strings.TrimSpace(b.Combo) != "" {
		b.Trigger = model.HotkeyTriggerCombo
	}
	if err := b.Validate(); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	cur := model.NormalizeActionShortcuts(c.config.Startup.ActionShortcuts)
	// Rebinding a default shortcut swaps the conflicting binding, so the
	// previous action remains reachable and the new binding has one owner.
	for key, prev := range cur {
		if key != id && b.Combo != "" && strings.EqualFold(prev.Combo, b.Combo) {
			cur[key] = cur[id]
		}
	}
	cur[id] = b
	c.config.Startup.ActionShortcuts = cur
	c.vm.ActionShortcuts = model.NormalizeActionShortcuts(cur)
	c.vm.Config = c.config
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleResetActionShortcutsLocked() error {
	defaults := model.DefaultActionShortcuts()
	c.config.Startup.ActionShortcuts = defaults
	c.vm.ActionShortcuts = model.NormalizeActionShortcuts(defaults)
	c.vm.Config = c.config
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleTrimEngineMemoryNowLocked() error {
	locale := c.vm.ActiveLocale
	eng := c.engine
	connected := c.vm.BackendConnected
	desk := c.desktop
	ctx := c.loopCtx
	go func() {
		var trimErr error
		if eng != nil && connected {
			tCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, trimErr = callEngineTrimMemory(tCtx, eng)
			cancel()
		}
		if desk != nil {
			_ = desk.TrimWorkingSet()
		}
		if trimErr != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: trimErr.Error()})
			return
		}
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "success", toastMsg: i18n.T(locale, "toast.memory_trimmed")})
	}()
	return nil
}

func (c *Core) handleSetLowMemoryConfigLocked(lm *model.LowMemoryConfig) error {
	if lm == nil {
		return nil
	}
	c.config.LowMemory = *lm
	c.config.LowMemory.IdleSeconds = lm.IdleDelaySeconds()
	c.config.PerformanceMode = model.PerformanceAdvanced
	c.applyPerformanceLocked()
	return nil
}

func (c *Core) applyPerformanceLocked() {
	c.vm.Config = c.config
	c.vm.LowMemory = c.config.EffectiveLowMemory()
	if c.panelHidden {
		c.scheduleIdleReleaseLocked()
	}
	if c.config.ReduceEffects() && c.iconWarmCancel != nil {
		c.iconWarmCancel()
		c.iconWarmCancel = nil
	}
	c.persistConfigLocked()
}

func (c *Core) handleStartHotkeyCaptureLocked(surface model.SurfaceMode, trigger model.HotkeyTrigger, shortcutID string) error {
	id := strings.TrimSpace(shortcutID)
	if id != "" {
		defaults := model.DefaultActionShortcuts()
		if _, ok := defaults[id]; !ok {
			err := model.NewError(model.ErrInvalidQuery, fmt.Sprintf("unknown action shortcut %q", id))
			c.setErrorToastLocked(err)
			return err
		}
		if !trigger.IsValid() {
			trigger = model.HotkeyTriggerCombo
		}
		c.vm.RecordingShortcutID = id
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = trigger
		err := c.desktop.StartHotkeyCapture(trigger, 350, func(b model.HotkeyBinding) {
			cp := b
			c.emitInternal(internalEvent{
				kind:            evHotkeyCaptured,
				shortcutID:      id,
				capturedBinding: &cp,
			})
		}, func() {
			c.emitInternal(internalEvent{kind: evHotkeyCaptureCancelled})
		})
		if err != nil {
			c.vm.RecordingShortcutID = ""
			c.vm.RecordingHotkeySurface = ""
			c.vm.RecordingHotkeyTrigger = ""
			c.setErrorToastLocked(err)
			return err
		}
		return nil
	}

	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	var currentBinding model.HotkeyBinding
	if surface == model.FloatingSearchHotkey {
		currentBinding = c.config.Startup.FloatingHotkey
	} else if surface == model.SurfaceLaunchpad {
		currentBinding = c.vm.LaunchpadHotkey
	} else {
		currentBinding = c.vm.SearchHotkey
	}
	if !trigger.IsValid() {
		trigger = currentBinding.Trigger
	}
	threshold := currentBinding.ThresholdMs
	if threshold <= 0 {
		if trigger == model.HotkeyTriggerLongPress {
			threshold = 450
		} else {
			threshold = 350
		}
	}

	c.vm.RecordingShortcutID = ""
	c.vm.RecordingHotkeySurface = surface
	c.vm.RecordingHotkeyTrigger = trigger
	err := c.desktop.StartHotkeyCapture(trigger, threshold, func(b model.HotkeyBinding) {
		cp := b
		c.emitInternal(internalEvent{
			kind:            evHotkeyCaptured,
			hotkeySurface:   surface,
			capturedBinding: &cp,
		})
	}, func() {
		c.emitInternal(internalEvent{kind: evHotkeyCaptureCancelled})
	})
	if err != nil {
		c.vm.RecordingShortcutID = ""
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = ""
		c.setErrorToastLocked(err)
		return err
	}
	return nil
}

func (c *Core) handleLaunchNTFSHelperElevatedLocked(helperPath string) error {
	// ShellExecute can wait on the user's consent. Keep the event loop free
	// and coalesce repeated clicks until this request has finished.
	if c.ntfsPollCancel != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(c.loopCtx)
	c.ntfsPollCancel = cancel
	eng := c.engine
	connected := c.vm.BackendConnected
	go func() {
		result := internalEvent{kind: evNTFSLaunchFinished}
		defer func() { c.emitInternal(result) }()
		result.err = c.desktop.LaunchNTFSHelperElevated(helperPath)
		if result.err != nil || eng == nil || !connected || ctx.Err() != nil {
			return
		}
		// Hello asks the bridge to re-evaluate the session and returns the
		// current capabilities. No need to request the full diagnostics here.
		probe, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		for delay := 150 * time.Millisecond; probe.Err() == nil; delay = min(delay*2, 2*time.Second) {
			request, done := context.WithTimeout(probe, 2*time.Second)
			hello, err := eng.Hello(request)
			done()
			if err == nil && hello != nil {
				if h := hello.Capabilities.NTFSHelper; h != nil && h.Available {
					cp := *h
					result.ntfsHelperInfo = &cp
					return
				}
			}
			select {
			case <-probe.Done():
				result.err = probe.Err()
				return
			case <-time.After(delay):
			}
		}
	}()
	return nil
}

func (c *Core) handleNTFSHelperOnlineLocked(info *model.NTFSHelperInfo) {
	if info != nil {
		cp := *info
		c.vm.NTFSHelper = &cp
		if c.vm.Capabilities.Engine != nil {
			c.vm.Capabilities.Engine.NTFSHelper = &cp
			c.vm.Capabilities.Engine.NTFSAccelerationAvailable = cp.Available || cp.Running
		}
	}
	c.refreshSourceModeViewsLocked()
	c.refreshIndexingProgressLocked()
	if c.engine == nil || !c.vm.BackendConnected {
		return
	}
	c.spawnSourcesRefresh()
	c.spawnDiagnosticsRefresh(false)
	// The bridge owns the routing decision. An explicit directory scan
	// stays a directory scan and Auto must remain Auto across restarts.
}

func (c *Core) handleExportDiagnosticsJSONLocked(exportPath string) error {
	outPath := exportPath
	defaultName := fmt.Sprintf("deziromenu-diagnostics-%s.json", c.opts.Now().Format("20060102-150405"))
	if outPath == "" {
		if chosen, err := c.desktop.SaveFile(i18n.T(c.vm.ActiveLocale, "settings.data.export_diagnostics"), defaultName); err == nil {
			if chosen == "" {
				return nil // User cancelled native Save dialog.
			}
			outPath = chosen
		} else if c.opts.Paths.StateDir != "" {
			outPath = filepath.Join(c.opts.Paths.StateDir, defaultName)
		} else {
			outPath = filepath.Join(os.TempDir(), defaultName)
		}
	}

	summary := c.manualSummaryLocked()
	raw, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	if err := persistence.WriteFileAtomic(outPath, raw, 0o600); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.vm.SanitizedDiagnosticsText = string(raw)
	c.setToastLocked("success", i18n.Tf(c.vm.ActiveLocale, "toast.diagnostics_exported", outPath))
	return nil
}

func (c *Core) handleSetThemeLocked(scheme model.ColorScheme) error {
	if !scheme.IsValid() {
		err := model.NewError(model.ErrInvalidQuery, fmt.Sprintf("invalid color scheme %q", scheme))
		c.setErrorToastLocked(err)
		return err
	}
	c.config.Appearance.ColorScheme = scheme
	c.config.Appearance.Theme = string(scheme)
	c.vm.Config = c.config
	c.vm.ColorScheme = scheme
	c.vm.ResolvedTheme = resolveColorScheme(scheme, c.desktop.SystemTheme(c.loopCtx))
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleSetLanguageLocked(lang model.Language) error {
	if !lang.IsValid() {
		err := model.NewError(model.ErrInvalidQuery, fmt.Sprintf("invalid language %q", lang))
		c.setErrorToastLocked(err)
		return err
	}
	prevLocale := c.vm.ActiveLocale
	c.config.Appearance.Language = lang
	c.vm.Config = c.config
	c.vm.Language = lang
	c.vm.ActiveLocale = i18n.ResolveLocale(lang, i18n.DetectSystemLocale())
	if c.vm.Scope == model.ScopeAll {
		c.vm.ScopeSubtitle = i18n.T(c.vm.ActiveLocale, "scope.all.subtitle")
	}
	c.refreshIndexingProgressLocked()
	c.persistConfigLocked()
	if c.vm.ActiveLocale != prevLocale {
		c.notifyLocaleChangedAsync(c.vm.ActiveLocale)
	}
	return nil
}

func (c *Core) syncAppearanceViewLocked() {
	prevLocale := c.vm.ActiveLocale
	c.vm.Material = c.config.Appearance.Material
	c.vm.ResolvedMaterial = c.config.Appearance.Material
	c.vm.Opacity = c.config.Appearance.Opacity
	c.vm.LaunchpadIconSize = c.config.Appearance.LaunchpadIconSize
	c.vm.LaunchpadLabelMaxChars = c.config.Appearance.LaunchpadLabelMaxChars
	c.vm.FontFamily = c.config.Appearance.FontFamily
	c.vm.TaskbarResident = c.config.Startup.TaskbarResident
	c.vm.TaskbarPosition = model.NormalizeTaskbarPosition(c.config.Startup.TaskbarPosition)
	c.vm.ActionShortcuts = model.NormalizeActionShortcuts(c.config.Startup.ActionShortcuts)
	c.vm.LowMemory = c.config.EffectiveLowMemory()
	c.vm.ColorScheme = c.config.Appearance.ColorScheme
	c.vm.ResolvedTheme = resolveColorScheme(c.config.Appearance.ColorScheme, c.desktop.SystemTheme(c.loopCtx))
	c.vm.Language = c.config.Appearance.Language
	c.vm.ActiveLocale = i18n.ResolveLocale(c.config.Appearance.Language, i18n.DetectSystemLocale())
	if c.vm.Scope == model.ScopeAll {
		c.vm.ScopeSubtitle = i18n.T(c.vm.ActiveLocale, "scope.all.subtitle")
	}
	c.refreshIndexingProgressLocked()
	if c.vm.ActiveLocale != prevLocale {
		c.notifyLocaleChangedAsync(c.vm.ActiveLocale)
	}
}

func (c *Core) handleSetSurfaceHotkeyLocked(surface model.SurfaceMode, binding *model.HotkeyBinding) error {
	if binding == nil {
		return model.NewError(model.ErrInvalidQuery, "hotkey_binding is required")
	}
	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	if err := binding.Validate(); err != nil {
		c.setErrorToastLocked(err)
		return err
	}

	if surface == model.FloatingSearchHotkey {
		if c.config.Startup.FloatingHotkey != *binding {
			c.config.Startup.FloatingHotkey = *binding
			c.vm.Config = c.config
			c.persistConfigLocked()
		}
		return c.syncFloatingHotkeyLocked()
	}
	if c.vm.FloatingHotkeyStatus.State == model.HotkeyActive && sameHotkey(*binding, c.config.Startup.FloatingHotkey) {
		err := model.NewError(model.ErrInvalidQuery, i18n.T(c.vm.ActiveLocale, "hotkey.inUse"))
		c.setErrorToastLocked(err)
		return err
	}
	c.subMu.RLock()
	var onActivate func()
	if surface == model.SurfaceLaunchpad {
		onActivate = c.onLaunchpadHotkeyActivate
	} else {
		onActivate = c.onSearchHotkeyActivate
		if onActivate == nil {
			onActivate = c.onHotkeyActivate
		}
	}
	c.subMu.RUnlock()

	st, err := c.desktop.RegisterSurfaceHotkey(c.loopCtx, surface, *binding, onActivate)
	if surface == model.SurfaceLaunchpad {
		c.config.Startup.LaunchpadHotkey = *binding
		c.vm.LaunchpadHotkey = *binding
		c.vm.LaunchpadHotkeyStatus = st
	} else {
		c.config.Startup.SearchHotkey = *binding
		c.config.Startup.Hotkey = binding.DisplayString()
		c.vm.SearchHotkey = *binding
		c.vm.SearchHotkeyStatus = st
		c.vm.HotkeyStatus = st
		if c.vm.Capabilities.Desktop != nil {
			c.vm.Capabilities.Desktop.HotkeyState = st.State
			c.vm.Capabilities.Desktop.HotkeyBinding = st.Bound
			c.vm.Capabilities.Desktop.HotkeyReason = st.Reason
		}
	}
	c.vm.Config = c.config
	c.persistConfigLocked()

	if err != nil {
		c.setToastLocked("warning", st.Reason)
		return err
	}
	return nil
}

// NotifySurfaceHotkeyStatus updates Search or Launchpad hotkey status after external native registration.
func (c *Core) NotifySurfaceHotkeyStatus(surface model.SurfaceMode, st desktop.HotkeyStatus) {
	cp := st
	c.emitInternal(internalEvent{kind: evSurfaceHotkeyUpdated, hotkeySurface: surface, hotkeySt: &cp})
}

func (c *Core) handleUpdateHotkeyLocked(accelerator string) error {
	c.config.Startup.Hotkey = accelerator
	c.vm.Config = c.config
	c.persistConfigLocked()

	// Preserve the UI's synchronous native activation callback (AC-UX-06) when re-registering from settings.
	c.subMu.RLock()
	onActivate := c.onHotkeyActivate
	c.subMu.RUnlock()
	st, err := c.desktop.RegisterHotkey(c.loopCtx, accelerator, onActivate)
	c.vm.HotkeyStatus = st
	if c.vm.Capabilities.Desktop != nil {
		c.vm.Capabilities.Desktop.HotkeyState = st.State
		c.vm.Capabilities.Desktop.HotkeyBinding = st.Bound
		c.vm.Capabilities.Desktop.HotkeyReason = st.Reason
	}
	if err != nil {
		c.setToastLocked("warning", "快捷键注册未成功: "+st.Reason)
		return err
	}
	return nil
}

func (c *Core) handleSetAutostartLocked(enabled bool) error {
	if err := c.desktop.SetAutostart(c.loopCtx, enabled); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.vm.AutostartEnabled = enabled
	c.config.Startup.LaunchOnLogin = enabled
	c.vm.Config = c.config
	c.persistConfigLocked()
	return nil
}

func (c *Core) handleExportConfigLocked(exportPath string) error {
	data, err := persistence.BuildExportBundle(runtime.GOOS, c.config, c.catalog.ExportState(), c.vm.Sources)
	if err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	if exportPath != "" {
		if err := persistence.WriteFileAtomic(exportPath, data, 0o600); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
	}
	c.setToastLocked("success", "配置已导出（不含历史与正文内容）")
	return nil
}

func (c *Core) handleImportConfigLocked(importPath string, raw []byte) error {
	var err error
	if len(raw) == 0 && importPath != "" {
		raw, err = os.ReadFile(importPath)
		if err != nil {
			c.setErrorToastLocked(err)
			return err
		}
	}
	res, err := persistence.ImportExportBundle(raw, runtime.GOOS)
	if err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.config = res.Config
	c.vm.Config = c.config
	c.syncAppearanceViewLocked()
	c.persistConfigLocked()

	// Merge imported overrides, categories, and manual apps (cross-OS foreign entries marked PendingRepair).
	existingSys := c.catalog.systemApps
	c.catalog = NewAppCatalog(res.AppsState)
	c.catalog.systemApps = existingSys
	c.catalog.dirtyIndex = true
	c.persistAppsStateLocked()
	c.refreshCatalogViewsAndQueryLocked()

	msg := "配置导入完成"
	if res.PendingRepairApps > 0 || res.PendingRepairSource > 0 {
		msg = fmt.Sprintf("配置已导入（%d 个应用、%d 个源标记为待修复）", res.PendingRepairApps, res.PendingRepairSource)
	}
	c.setToastLocked("success", msg)
	return nil
}

func (c *Core) spawnDiagnosticsRefresh(includeUnsanitized bool) {
	manual := c.vm.ActiveView == ViewDiagnostics
	ctx := c.loopCtx
	iconStats := c.desktop.IconCacheStats()
	deskCap := c.desktop.Capabilities(ctx)
	localErrors := make(map[model.ErrorCode]int, len(c.recentErrors))
	for k, v := range c.recentErrors {
		localErrors[k] = v
	}
	uptime := int64(c.opts.Now().Sub(c.startedAt).Seconds())

	go func() {
		var summary model.DiagnosticsSummary
		var tasks *model.TaskDiagnostics
		if manual {
			tasks = c.taskSnapshot()
		}
		if c.engine != nil {
			dCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if engDiag, err := c.engine.DiagnosticsSummary(dCtx, includeUnsanitized); err == nil && engDiag != nil {
				summary = *engDiag
			}
		}
		if summary.Version.AppName == "" {
			summary.Version = model.CurrentVersionInfo()
			summary.UptimeSec = uptime
		}
		summary.Tasks = tasks
		summary.Capabilities.Desktop = &deskCap
		summary.Memory.IconCacheBytes = iconStats.UsedBytes
		summary.Processes = append(summary.Processes, platform.ProcessMemoryStats().Usage("deziromenu", os.Getpid()))
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if summary.Memory.GoHeapBytes == 0 {
			summary.Memory.GoHeapBytes = mem.HeapAlloc
			summary.Memory.GoSysBytes = mem.Sys
		}
		if summary.RecentErrorCounts == nil {
			summary.RecentErrorCounts = make(map[model.ErrorCode]int)
		}
		for k, v := range localErrors {
			summary.RecentErrorCounts[k] += v
		}
		if !includeUnsanitized {
			home, _ := os.UserHomeDir()
			user := os.Getenv("USERNAME")
			if user == "" {
				user = os.Getenv("USER")
			}
			summary = persistence.SanitizeDiagnostics(summary, home, user)
		}
		c.emitInternal(internalEvent{
			kind:        evDiagnosticsLoaded,
			diagnostics: &summary,
		})
	}()
}

func (c *Core) handleDiagnosticsLoadedLocked(ev internalEvent) {
	if ev.diagnostics == nil {
		return
	}
	cp := *ev.diagnostics
	c.vm.Diagnostics = &cp
	if cp.Capabilities.Engine != nil && cp.Capabilities.Engine.NTFSHelper != nil {
		c.vm.NTFSHelper = cloneNTFSHelperInfo(cp.Capabilities.Engine.NTFSHelper, cp.Capabilities.Engine.NTFSAccelerationAvailable, cp.Capabilities.Engine.Platform)
		if c.vm.Capabilities.Engine != nil {
			c.vm.Capabilities.Engine.NTFSHelper = cloneNTFSHelperInfo(cp.Capabilities.Engine.NTFSHelper, cp.Capabilities.Engine.NTFSAccelerationAvailable, cp.Capabilities.Engine.Platform)
			c.vm.Capabilities.Engine.NTFSAccelerationAvailable = cp.Capabilities.Engine.NTFSAccelerationAvailable
		}
		c.refreshSourceModeViewsLocked()
	}
	if raw, err := json.MarshalIndent(cp, "", "  "); err == nil {
		c.vm.SanitizedDiagnosticsText = string(raw)
	}
}

func (c *Core) taskSnapshot() *model.TaskDiagnostics {
	if c.workers == nil {
		return nil
	}
	w := c.workers.Stats()
	m := mcpactivity.Read(c.opts.Paths.RuntimeDir)
	d := &model.TaskDiagnostics{
		LuaPID: w.LuaPID, PreviewPID: w.PreviewPID, ToolPID: w.ToolPID,
		MCPActive: m.Active, MCPPIDs: m.PIDs, Partial: m.Partial, MCPCancelled: m.Cancelled, MCPTimeouts: m.Timeouts, MCPLastError: m.LastError,
		Admitted: w.Admitted, QueueLimit: worker.MaxQueue, Cancelled: w.Cancelled, Timeouts: w.Timeouts, LastError: w.LastError,
		LuaBudgetBytes: worker.LuaBudgetBytes, LuaInstructions: worker.LuaInstructions, FrameBytes: worker.MaxFrame,
		QueryMS: worker.QueryDeadline.Milliseconds(), ActionMS: worker.ActionDeadline.Milliseconds(), ToolMS: worker.ToolDeadline.Milliseconds(),
	}
	if w.LuaPID != 0 {
		d.LuaActive = 1
	}
	if w.ToolPID != 0 {
		d.ToolActive = 1
	}
	if w.PreviewPID != 0 {
		d.PreviewActive = 1
	}
	if w.PluginPreview {
		d.PreviewActive++
		if d.PreviewPID == 0 {
			d.PreviewPID = w.LuaPID
		}
	}
	return d
}

func (c *Core) manualSummaryLocked() model.DiagnosticsSummary {
	deskCap := c.desktop.Capabilities(c.loopCtx)
	summary := model.DiagnosticsSummary{
		Version:   model.CurrentVersionInfo(),
		OwnerMode: c.vm.BackendOwnerMode,
		UptimeSec: int64(c.opts.Now().Sub(c.startedAt).Seconds()),
		Capabilities: model.Capability{
			Desktop: &deskCap,
			Engine:  c.vm.Capabilities.Engine,
		},
		Sources:           append([]model.IndexStatus(nil), c.vm.IndexStatuses...),
		RecentErrorCounts: c.recentErrors,
		Sanitized:         true,
	}
	if c.vm.Diagnostics != nil {
		summary = *c.vm.Diagnostics
		summary.Capabilities.Desktop = &deskCap
	}
	summary.Memory.IconCacheBytes = c.desktop.IconCacheStats().UsedBytes
	home, _ := os.UserHomeDir()
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	summary = persistence.SanitizeDiagnostics(summary, home, user)
	summary.Tasks = c.taskSnapshot()
	return summary
}

func (c *Core) handleCopyDiagnosticsLocked() error {
	// Never reuse an older, potentially unsanitized diagnostics string.
	raw, err := json.MarshalIndent(c.manualSummaryLocked(), "", "  ")
	if err != nil {
		return err
	}
	text := string(raw)
	c.vm.SanitizedDiagnosticsText = text
	if err := c.desktop.CopyText(c.loopCtx, text); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.setToastLocked("success", i18n.T(c.vm.ActiveLocale, "diag.copied"))
	return nil
}

func (c *Core) handleStopDaemonLocked() error {
	if c.engine == nil || !c.vm.BackendConnected {
		return model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
	}
	ctx := c.loopCtx
	go func() {
		sCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := c.engine.DaemonStop(sCtx, "user requested stop from UI"); err != nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: "停止后台服务失败: " + err.Error()})
			return
		}
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "info", toastMsg: "已发送停止后台索引服务请求"})
	}()
	return nil
}

// Helper for UI wiring: expose DesktopPort HotkeyStatus refresh after external native registration.
func (c *Core) NotifyHotkeyStatus(st desktop.HotkeyStatus) {
	cp := st
	c.emitInternal(internalEvent{kind: evHotkeyUpdated, hotkeySt: &cp})
}
