package seekfs

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type route struct {
	ep                endpoint
	sourceID, root    string
	content, elevated bool
}

func (e *Engine) run() {
	defer close(e.done)
	defer func() { e.walk.stop() }()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-e.wake:
		case <-timer.C:
		}
		e.mu.Lock()
		if e.parked {
			// Never wake a sleeping index just to retry a failed idle RPC.
			retry := e.idleRequested
			remote, walk, trim, unload := e.remote, e.walkEndpoint, e.trimIdle, e.unloadIdle
			e.mu.Unlock()
			if retry {
				e.pauseWorkers(timer, remote, walk, trim, unload)
			}
			continue
		}
		deferContent := e.contentSleeping
		resume := e.resuming
		// A health poll must not resume journals or document extraction.
		activate := resume != nil || e.resumePending || len(e.rebuild) > 0
		// Changes during a build cancel that build; the next pass always observes
		// a complete immutable copy of the most recent configuration.
		ctx, cancel := context.WithCancel(e.ctx)
		e.buildCancel = cancel
		cfg := e.cfg
		jobs := e.rebuild
		e.rebuild = make(map[string]string)
		e.mu.Unlock()
		delay := e.reconcile(ctx, cfg, jobs, deferContent, activate)
		cancel()
		e.mu.Lock()
		if e.cfg.Revision != cfg.Revision {
			// Preserve manual jobs when another source changes mid-build.
			for id, op := range jobs {
				if e.cfg.index(id) >= 0 && e.rebuild[id] == "" {
					e.rebuild[id] = op
				}
			}
		}
		e.buildCancel = nil
		if resume != nil && e.resuming == resume && cfg.Revision == e.cfg.Revision {
			e.finishResumeLocked(deferContent)
		}
		if e.idleRequested && cfg.Revision == e.cfg.Revision && e.canParkLocked() {
			remote, walk, trim, unload := e.remote, e.walkEndpoint, e.trimIdle, e.unloadIdle
			e.parked = true
			e.idleRequested = false
			e.contentSleeping = e.contentSleeping || e.walk != nil && !slices.ContainsFunc(e.routes, func(r route) bool { return !r.content && r.ep == e.walkEndpoint })
			for _, src := range e.cfg.Sources {
				if !active(src, e.cfg) || !src.ContentPolicy.Enabled {
					continue
				}
				st := e.status[src.SourceID]
				st.ContentDormant = true
				if st.Stage == model.IndexStageExtracting {
					st.Stage = model.IndexStageReady
					st.Counts.PendingExtract = 0
				}
				e.setStatusLocked(st)
			}
			e.routes = nil
			e.mu.Unlock()
			timer.Stop()
			e.pauseWorkers(timer, remote, walk, trim, unload)
			continue
		}
		if e.resuming != nil && e.loading {
			delay = min(delay, 250*time.Millisecond)
		}
		if e.idleRequested {
			delay = min(delay, 2*time.Second)
		}
		e.mu.Unlock()
		timer.Reset(delay)
	}
}

func (e *Engine) finishResumeLocked(deferredContent bool) {
	// A content request can join a filename-only resume during reconcile.
	// The retained walk process may still be asleep with no published route.
	if deferredContent && !e.contentSleeping {
		e.notifyLocked()
		return
	}
	if !e.loading || e.queryable {
		close(e.resuming)
		e.resuming = nil
	}
}

// Only an explicit release policy can unload an acknowledged idle worker.
// Leave the elevated controller alive to keep the current UAC grant.
func (e *Engine) pauseWorkers(timer *time.Timer, remote, walk endpoint, trim, unload bool) {
	pause := func(ep endpoint) bool {
		if ep.pid == 0 || ep.pipe == "" {
			return true
		}
		ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
		defer cancel()
		res, err := ep.call(ctx, request{Command: "info", MenuStandby: true, MenuIdle: trim && !unload})
		return err == nil && res.MenuStandby && (!unload || !res.MenuBusy && !res.MenuWriting && !res.Loading)
	}
	ok := remote.controller == 0 || pause(remote)
	if !pause(walk) {
		ok = false
	}
	e.mu.Lock()
	current := func() bool { return e.parked && e.ctx.Err() == nil && e.trimIdle == trim && e.unloadIdle == unload }
	if ok && unload && trim && current() {
		// Process ownership stays on the reconciliation goroutine. Do not
		// hold the search lock during process shutdown or a controller RPC.
		proc := e.walk
		e.walk = nil
		e.walkKey = ""
		e.walkEndpoint = endpoint{}
		e.mu.Unlock()
		proc.stop()
		if remote.controller > 0 && remote.pid > 0 {
			ctx, cancel := context.WithTimeout(e.ctx, 4*time.Second)
			reply, err := controlRequest(ctx, remote.controller, sessionRequest{Action: "park"})
			cancel()
			ok = err == nil && reply.Parked && reply.PID == 0
		}
		e.mu.Lock()
		if ok && remote.controller > 0 {
			e.remote = endpoint{controller: remote.controller}
			e.managedKey = ""
		}
	}
	defer e.mu.Unlock()
	if !current() {
		return
	}
	e.idleRequested = !ok
	if !ok {
		timer.Reset(30 * time.Second)
	}
}

// Called by run only, after a fresh health probe. Never reap a query,
// a pending manual job, or an in-progress initial index build.
func (e *Engine) canParkLocked() bool {
	if e.searches != 0 || e.resuming != nil || len(e.rebuild) > 0 || e.loading || e.maintaining {
		return false
	}
	for _, src := range e.cfg.Sources {
		if !active(src, e.cfg) {
			continue
		}
		st := e.status[src.SourceID]
		// A live walk delta can be regenerated from the persisted base and
		// filesystem. A full build or a fold publishing it must finish.
		if st.Coverage.Building || (st.Stage == model.IndexStageExtracting && !e.deltaOnly) || st.Stage == model.IndexStageCommitting || st.Stage == model.IndexStageLoadingContent {
			return false
		}
	}
	return true
}

func active(s model.Source, c configuration) bool {
	return !c.Paused[s.SourceID] && (s.NamePolicy.Enabled || s.ContentPolicy.Enabled)
}
func drive(s model.Source) string { return strings.ToUpper(filepath.VolumeName(s.NativeRoot)) }
func eligible(s model.Source) bool {
	fs := s.FilesystemIdentity
	return s.Mode != model.SourceModeDirectoryWalk && validVolume(drive(s)) && !fs.Network && !fs.Removable && strings.EqualFold(fs.FSType, "NTFS")
}
func compactRoots(in []string) []string {
	roots := slices.Clone(in)
	sort.Slice(roots, func(i, j int) bool {
		if len(roots[i]) != len(roots[j]) {
			return len(roots[i]) < len(roots[j])
		}
		return roots[i] < roots[j]
	})
	var out []string
	for _, r := range roots {
		if !slices.ContainsFunc(out, func(parent string) bool { return platform.PathUnderRoot(r, parent, false) }) {
			out = append(out, r)
		}
	}
	return out
}
func seekDB(dir, root string) string {
	return filepath.Join(dir, fmt.Sprintf("walk-%x.gsi", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root))))))
}

// seekfs serves the base plus its delta during a scope or extractor
// refresh. Its advisory "degraded" may persist until the next fold even
// after the queue drains. It does not invalidate the NTFS filename DB.
func (ch contentStatus) servingDelta() bool {
	return ch.State == "degraded" && (ch.ScopeReconcile || ch.ExtractorRefresh) &&
		ch.BuildError == "" && !ch.Incomplete && !ch.Partial && (ch.SidecarCap <= 0 || ch.SidecarBytes <= ch.SidecarCap)
}

func reportContentError(st *model.IndexStatus, names bool, reason string) {
	if names {
		st.ContentError = reason
		return
	}
	st.State = model.SourceStateDegraded
	st.Reason = reason
	st.Coverage = model.Coverage{Partial: true, State: model.CoveragePartialSourceError, Hint: reason}
}

func cachedContent(cfg configuration, dir string) bool {
	var roots []string
	for _, src := range cfg.Sources {
		if active(src, cfg) {
			roots = append(roots, contentRoots(src)...)
		}
	}
	if len(roots) == 0 {
		return false
	}
	for _, r := range compactRoots(roots) {
		db := seekDB(dir, r)
		for _, file := range []string{db, strings.TrimSuffix(db, ".gsi") + ".gsx"} {
			st, err := os.Stat(file)
			if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				return false
			}
		}
	}
	return true
}

func isTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)
}

func (e *Engine) reconcile(ctx context.Context, cfg configuration, jobs map[string]string, deferContent, activate bool) time.Duration {
	e.loading = true
	e.queryable = false
	var remote endpoint
	var info response
	var managed bool
	var err error
	if !e.isolated || e.override != "" {
		probe, done := context.WithTimeout(ctx, 8*time.Second)
		remote, managed, info, err = findService(probe, e.override, activate)
		done()
	}
	// A supervisor with a live private endpoint may still be opening
	// mapped indexes. Never start a competing directory walk on a timeout.
	if managed && isTimeout(err) && e.probeTimeouts < 3 {
		e.probeTimeouts++
		// No work was accepted yet. Preserve user-requested rebuilds.
		e.mu.Lock()
		for id, op := range jobs {
			if e.cfg.index(id) >= 0 && e.rebuild[id] == "" {
				e.rebuild[id] = op
			}
		}
		e.mu.Unlock()
		return time.Duration(e.probeTimeouts) * time.Second
	}
	e.probeTimeouts = 0
	// A parked controller owns the UAC session without a data endpoint.
	// Never count a failed probe or a third-party pipe as a parked owner.
	parked := managed && err == nil && remote.controller > 0 && remote.pipe == ""
	var wanted, rebuild []string
	var refreshWalk, refreshContent []string
	for _, s := range cfg.Sources {
		job := jobs[s.SourceID]
		if job == "all" || job == "content" {
			refreshContent = append(refreshContent, s.NativeRoot)
		}
		if !active(s, cfg) {
			continue
		}
		if eligible(s) && s.NamePolicy.Enabled {
			wanted = append(wanted, drive(s))
			if job == "all" || job == "names" {
				rebuild = append(rebuild, drive(s))
			}
		}
	}
	wanted, rebuild = unique(wanted), unique(rebuild)
	// The session compares the complete requested volume set. It can pause
	// or replace a build while the old service is still loading.
	available := parked || info.OK && info.Elevated
	if managed && available && (len(wanted) > 0 || !parked && cfg.Revision != 0) {
		suffix := ":" + strings.Join(wanted, ",")
		if e.managedKey != remote.pipe+suffix || len(rebuild) > 0 {
			sc, done := context.WithTimeout(ctx, 35*time.Second)
			var next endpoint
			next, err = sessionCall(sc, sessionRequest{Action: "sync", Volumes: wanted, Rebuild: rebuild})
			done()
			if err == nil {
				e.managedKey = next.pipe + suffix
				// A later edit should not repeat a rebuild already accepted
				// by the supervisor. A queued content pass still has to run.
				for _, s := range cfg.Sources {
					if !active(s, cfg) || !s.NamePolicy.Enabled || !eligible(s) {
						continue
					}
					switch jobs[s.SourceID] {
					case "names":
						delete(jobs, s.SourceID)
					case "all":
						jobs[s.SourceID] = "content"
					}
				}
				if remote != next {
					remote = next
					info, err = remote.info(ctx)
					if err == nil {
						parked = false
						available = info.Elevated && info.OK
					}
				}
			}
		}
	}
	h := model.NTFSHelperInfo{Installed: e.exe != "" || info.OK || parked, Running: info.OK || parked, Available: available,
		Elevated: info.Elevated || parked, HelperVersion: info.Version, ActiveMode: model.SourceModeDirectoryWalk, ModeSummary: "seekfs service"}
	if h.Available {
		h.ActiveMode = model.SourceModeNTFSAccelerated
	}
	if err != nil {
		h.FallbackReason = "seekfs NTFS service is not running"
	}
	volumes := map[string]volumeState{}
	for _, db := range info.DBs {
		if db.Source == "usn" || e.override != "" {
			volumes[strings.ToUpper(db.Volume)] = volumeState{Volume: db.Volume, Indexed: true, State: db.State, Entries: db.Entries, Error: db.StaleReason}
		}
	}
	if managed && !info.Loading && err == nil && slices.ContainsFunc(wanted, func(v string) bool { return !volumes[v].Indexed }) {
		// Failed volumes are kept in settings, healthy ones remain queryable.
		sc, done := context.WithTimeout(ctx, time.Second)
		r, queryErr := remote.call(sc, request{Command: "settings-get"})
		done()
		if queryErr == nil {
			for _, v := range r.Settings.Volumes {
				if v.State == "error" {
					volumes[strings.ToUpper(v.Volume)] = v
				}
			}
		}
	}
	if ctx.Err() != nil {
		return time.Second
	}
	var pending []route
	var walkRoots []string
	var status []model.IndexStatus
	options := serviceOptions{exe: e.exe, dir: e.dir, budget: cfg.Budget, exclude: slices.Clone(e.protected), skip: slices.Clone(cfg.Content),
		walkSkip: append(slices.Clone(e.protected), cfg.Names...)}
	var retained []string
	offline := map[string]error{}
	delay := 30 * time.Second
	if len(cfg.Sources) == 0 {
		delay = 5 * time.Minute
	}
	for _, s := range cfg.Sources {
		st := initialStatus(s, cfg.Paused[s.SourceID])
		if !active(s, cfg) {
			if cfg.Paused[s.SourceID] {
				retained = append(retained, s.NativeRoot)
				retained = append(retained, contentRoots(s)...)
			}
			status = append(status, st)
			continue
		}
		vol := volumes[drive(s)]
		useRemote := s.NamePolicy.Enabled && (e.override != "" || (eligible(s) && h.Available && (vol.Indexed || managed || info.Loading)))
		if useRemote {
			st.Mode = model.SourceModeNTFSAccelerated
			if !info.Elevated {
				st.Mode = model.SourceModeDirectoryWalk
			}
			switch {
			case !info.OK:
				statusError(&st, model.ErrBackendUnavailable, "seekfs service unavailable")
				delay = time.Second
			case updatePublishedVolume(&st, vol, info.MenuScanned[drive(s)]):
				// A snapshot remains searchable during replay and replacement.
				// Refresh promptly, including the first ready/failed transition.
				if st.Coverage.Building {
					delay = time.Second
				}
			case info.Loading || vol.State == "indexing":
				st.Counts.Scanned = max(vol.Entries, info.MenuScanned[drive(s)])
				delay = time.Second
			case vol.State == "error" || vol.State == "stale":
				statusError(&st, model.ErrIndexCorrupt, vol.Error)
			case !vol.Indexed && e.override == "":
				if err != nil {
					statusError(&st, model.ErrBackendUnavailable, err.Error())
				} else {
					delay = time.Second
				}
			case vol.Indexed && vol.Entries == 0 && eligible(s):
				// A fixed NTFS volume cannot publish an empty MFT.
				delay = 2 * time.Second
			default:
				ready(&st, vol.Entries)
			}
			if s.NamePolicy.Enabled && info.OK && (vol.Indexed || e.override != "") {
				pending = append(pending, route{ep: remote, sourceID: s.SourceID, root: s.NativeRoot, elevated: info.Elevated})
			}
		} else {
			st.Mode = model.SourceModeDirectoryWalk
			if s.NamePolicy.Enabled && eligible(s) {
				st.FallbackReason = "seekfs NTFS service unavailable for this drive"
			}
			if s.NamePolicy.Enabled && s.Mode == model.SourceModeNTFSAccelerated && !eligible(s) {
				st.FallbackReason = "NTFS acceleration needs a fixed local NTFS volume"
			}
			if s.NamePolicy.Enabled {
				// Only prune per-source rules if no other logical scope
				// could need these paths in the shared database.
				if len(cfg.Sources) == 1 && !s.ContentPolicy.Enabled {
					options.walkSkip = append(options.walkSkip, s.NamePolicy.ExcludePaths...)
					options.walkSkip = append(options.walkSkip, s.NamePolicy.ExcludeGlobs...)
				}
				if job := jobs[s.SourceID]; job == "all" || job == "names" {
					refreshWalk = append(refreshWalk, s.NativeRoot)
				}
				roots := []string{s.NativeRoot}
				// Never turn a declined elevation into a multi-million-file walk of
				// Windows, caches and the seekfs database. An explicit walk stays explicit.
				if platform.IsDriveRoot(s.NativeRoot) && eligible(s) {
					roots = fallbackFolders(s.NativeRoot)
					st.FallbackReason = "NTFS unavailable. Searching personal folders only."
					if len(roots) == 0 {
						statusError(&st, model.ErrPermissionDenied, st.FallbackReason)
					}
				}
				for _, root := range roots {
					pending = append(pending, route{sourceID: s.SourceID, root: root})
					walkRoots = append(walkRoots, root)
				}
			}
		}
		// Keep local document access at the caller's privilege level. Do not
		// enable the privileged process's automatic repository discovery.
		for _, root := range contentRoots(s) {
			r := route{sourceID: s.SourceID, root: root, content: true}
			if e.override != "" {
				r.ep = remote
			} else {
				options.addContentFolder(s, root)
				walkRoots = append(walkRoots, root)
			}
			pending = append(pending, r)
		}
		status = append(status, st)
	}
	// A filename query against a managed NTFS volume must not re-open
	// the document database. Restore it only for content or a changed policy.
	skipWalk := deferContent && len(jobs) == 0 && !slices.ContainsFunc(pending, func(r route) bool { return r.ep.pipe == "" && !r.content })
	if skipWalk {
		pending = slices.DeleteFunc(pending, func(r route) bool { return r.content && r.ep.pipe == "" })
		e.mu.RLock()
		for i := range status {
			prev := e.status[status[i].SourceID]
			if !active(cfg.Sources[i], cfg) || !cfg.Sources[i].ContentPolicy.Enabled {
				continue
			}
			status[i].ContentDormant = true
			if !cfg.Sources[i].NamePolicy.Enabled {
				ready(&status[i], prev.Counts.Indexed)
			}
			status[i].Counts.Extracted = prev.Counts.Extracted
			status[i].ContentError = prev.ContentError
		}
		e.mu.RUnlock()
	}
	var walkInfo response
	var walkErr error
	var online []string
	if e.override == "" && !skipWalk {
		for _, root := range compactRoots(walkRoots) {
			if st, err := os.Stat(root); err != nil || !st.IsDir() {
				offline[root] = fmt.Errorf("seekfs: directory unavailable: %s", root)
				retained = append(retained, root)
				continue
			}
			online = append(online, root)
		}
		walkInfo, walkErr = e.ensureWalk(ctx, online, options, refreshWalk, refreshContent, retained, activate)
	}
	if ctx.Err() != nil {
		return time.Second
	}
	// A cached walk can already serve its published base while seekfs
	// still reports loading for the in-memory delta. Do not treat this
	// as an initial build or hold a hidden worker open for a read-only diff.
	ch := walkInfo.Content
	e.deltaOnly = ch != nil && ch.Docs > 0 && (ch.State == "ready" || ch.State == "degraded") && ch.BuildError == ""
	walkOpening := walkInfo.Loading && !(e.deltaOnly && len(walkInfo.DBs) == len(online) && len(online) > 0 && walkErr == nil)
	if walkInfo.Loading || isTimeout(walkErr) {
		delay = time.Second
	}
	var routes []route
	contentCounted := false
	for _, r := range pending {
		i := cfg.index(r.sourceID)
		st := &status[i]
		if r.ep.pipe == "" {
			var offlineErr error
			for dir, err := range offline {
				if platform.PathUnderRoot(r.root, dir, false) {
					offlineErr = err
					break
				}
			}
			if offlineErr != nil {
				if r.content && cfg.Sources[i].NamePolicy.Enabled {
					st.ContentError = offlineErr.Error()
				} else {
					statusError(st, model.ErrSourceOffline, offlineErr.Error())
				}
				continue
			}
			root := ""
			for _, dir := range online {
				if platform.PathUnderRoot(r.root, dir, false) {
					root = dir
					break
				}
			}
			dbPath := seekDB(e.dir, root)
			var db *database
			for j := range walkInfo.DBs {
				if strings.EqualFold(walkInfo.DBs[j].Path, dbPath) {
					db = &walkInfo.DBs[j]
					break
				}
			}
			problem := walkErr
			if problem == nil {
				problem = e.walkFailures[root]
			}
			if problem == nil && !walkInfo.Loading {
				switch {
				case db == nil:
					problem = errors.New("seekfs did not load this directory")
				case db.State == "error" || db.State == "stale":
					problem = fmt.Errorf("seekfs: %s %s", db.State, db.StaleReason)
				}
			}
			if problem != nil {
				if r.content && cfg.Sources[i].NamePolicy.Enabled {
					st.ContentError = problem.Error()
				} else if st.Counts.Indexed > 0 {
					st.State = model.SourceStateDegraded
					st.Reason = problem.Error()
					st.Coverage = model.Coverage{Partial: true, State: model.CoveragePartialSourceError, Hint: st.Reason}
				} else {
					statusError(st, model.ErrBackendUnavailable, problem.Error())
				}
				continue
			}
			if e.walk == nil {
				continue
			}
			r.ep = e.walk.endpoint
			if db != nil && !walkOpening && st.State != model.SourceStateError && st.State != model.SourceStateDegraded && (!r.content || !cfg.Sources[i].NamePolicy.Enabled) {
				// A nested directory shares its parent's DB. Reporting all of the
				// parent's entries as its own would double count those files.
				n := st.Counts.Indexed
				if strings.EqualFold(root, r.root) {
					n += db.Entries
				}
				ready(st, n)
			}
		}
		if r.content {
			ch := walkInfo.Content
			if e.override != "" {
				ch = info.Content
			}
			if e.override == "" && walkInfo.Loading && ch != nil && ch.Docs == 0 && ch.BuildError == "" && (ch.State == "off" || ch.State == "unavailable" || ch.State == "degraded") {
				ch = nil
			}
			if ch == nil && !contentCounted && e.override == "" && st.State != model.SourceStateError && st.State != model.SourceStateDegraded {
				contentCounted = true
				st.Stage = model.IndexStageLoadingContent
				if walkInfo.Loading {
					delay = time.Second
				} else {
					delay = min(delay, 5*time.Second)
				}
			}
			if ch != nil && !contentCounted {
				// The service reports a single total across all loaded DBs.
				contentCounted = true
				st.Counts.Extracted = ch.Docs
				if ch.BuildError != "" {
					reportContentError(st, cfg.Sources[i].NamePolicy.Enabled, ch.BuildError)
				} else if ch.State == "reconciling" {
					st.Stage = model.IndexStageLoadingContent
					delay = time.Second
				} else if ch.State == "indexing" || ch.State == "building" || ch.QueueDepth > 0 || ch.BuildTotal > ch.BuildDone && ch.State != "ready" && !ch.servingDelta() {
					st.Stage = model.IndexStageExtracting
					st.Counts.PendingExtract = max(1, ch.QueueDepth, ch.BuildTotal-ch.BuildDone)
					st.Counts.Extracted = max(ch.Docs, ch.BuildDone)
					delay = time.Second
				} else if ch.State == "unavailable" || (ch.State == "degraded" && !ch.servingDelta()) || ch.State == "off" || ch.State == "stale" {
					reportContentError(st, cfg.Sources[i].NamePolicy.Enabled, ch.State)
				}
			}
		}
		if r.ep.pipe != "" {
			routes = append(routes, r)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ctx.Err() != nil || cfg.Revision != e.cfg.Revision {
		return time.Second
	}
	if !slices.Equal(e.routes, routes) {
		e.generation++
	}
	e.loading = walkOpening || info.Loading || isTimeout(walkErr) || isTimeout(err)
	// A published mmap and its searchable content base can serve queries
	// while seekfs is reconciling metadata in the background.
	e.queryable = (!info.Loading || len(info.DBs) > 0) && (!walkInfo.Loading || len(walkInfo.DBs) > 0 && (len(options.roots) == 0 || walkInfo.Content != nil && walkInfo.Content.Docs > 0)) && walkErr == nil && (!managed || err == nil)
	e.resumePending = false
	e.maintaining = walkInfo.MenuBusy || info.MenuBusy
	if !skipWalk {
		e.contentSleeping = false
	}
	e.routes = routes
	e.remote = remote
	e.walkEndpoint = endpoint{}
	if e.walk != nil {
		e.walkEndpoint = e.walk.endpoint
	}
	if e.helper != h {
		e.helper = h
		e.sendLocked(protocol.EventSourceChanged, map[string]string{"backend": "seekfs"})
	}
	for _, st := range status {
		st.Generation = e.generation
		if st.FallbackReason != "" && platform.IsDriveRoot(cfg.Sources[cfg.index(st.SourceID)].NativeRoot) {
			st.Coverage.Complete = false
			st.Coverage.Partial = true
			st.Coverage.Hint = st.FallbackReason
			st.Coverage.State = model.CoveragePartialSourceError
		}
		e.setStatusLocked(st)
	}
	return delay
}

func fallbackFolders(root string) []string {
	var roots []string
	for _, name := range []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos"} {
		dir := platform.PersonalFolder(name)
		if dir == "" || !platform.PathUnderRoot(dir, root, false) {
			continue
		}
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			roots = append(roots, dir)
		}
	}
	return roots
}

// updatePublishedVolume treats the last published file count and the
// progress of a new MFT enumeration as two separate quantities. Do not
// infer a repair from a busy service or match upstream error strings.
func updatePublishedVolume(st *model.IndexStatus, vol volumeState, scanned int64) bool {
	if !vol.Indexed || vol.Entries <= 0 {
		return false
	}
	switch vol.State {
	case "rebuilding":
		st.State = model.SourceStateRebuilding
		st.Counts.Scanned = scanned
	case "replaying":
		st.State = model.SourceStateCatchingUp
		st.Counts.Scanned = vol.Entries
	case "stale":
		// The repair failed, or an external service provided no recovery
		// signal. Keep partial results and the real failure visible.
		st.State = model.SourceStateDegraded
		st.Stage = ""
		st.Reason = vol.Error
		st.Coverage = model.Coverage{Partial: true, State: model.CoveragePartialSourceError, Hint: vol.Error}
	default:
		return false
	}
	st.Counts.Indexed = vol.Entries
	return true
}

func statusError(s *model.IndexStatus, code model.ErrorCode, reason string) {
	s.State = model.SourceStateError
	s.ErrorCode = code
	s.Reason = reason
	s.Stage = ""
	s.Coverage = model.Coverage{State: model.CoveragePartialSourceError, Partial: true, Hint: reason}
}
func ready(st *model.IndexStatus, n int64) {
	st.State = model.SourceStateReady
	st.Stage = model.IndexStageReady
	st.Counts.Indexed = n
	st.Counts.Scanned = n
	st.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
}

var privateDBPattern = regexp.MustCompile(`^(walk-[a-f0-9]{64})\.(gsi|gsx)(\..*)?$`)

func overlaps(root string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		return platform.PathUnderRoot(root, dir, false) || platform.PathUnderRoot(dir, root, false)
	})
}

// Forget only our hashed sidecars. Paused and offline locations keep their
// cached names, so a temporary disconnect does not trigger a full reindex.
func (e *Engine) cleanDatabases(roots, retained, refreshContent, documents []string) error {
	keep := map[string]bool{}
	keepContent := map[string]bool{}
	for _, r := range append(slices.Clone(roots), retained...) {
		base := strings.TrimSuffix(filepath.Base(seekDB(e.dir, r)), ".gsi")
		keep[base] = true
		keepContent[base] = (overlaps(r, documents) || overlaps(r, retained)) && !overlaps(r, refreshContent)
	}
	files, err := os.ReadDir(e.dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		match := privateDBPattern.FindStringSubmatch(f.Name())
		if match == nil || keep[match[1]] && (match[2] == "gsi" || keepContent[match[1]]) {
			continue
		}
		if err := os.Remove(filepath.Join(e.dir, f.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
func unique(list []string) []string { slices.Sort(list); return slices.Compact(list) }
func (e *Engine) ensureWalk(ctx context.Context, roots []string, o serviceOptions, reindex, resetContent, retained []string, activate bool) (response, error) {
	if len(roots) > 0 && e.exe == "" {
		return response{}, errors.New("seekfs.exe missing from the installation")
	}
	if err := o.finalizeProfiles(); err != nil {
		return response{}, err
	}
	o.roots = compactRoots(o.roots)
	o.exclude = unique(o.exclude)
	o.skip = unique(o.skip)
	o.formats = unique(o.formats)
	o.walkSkip = unique(o.walkSkip)
	// A settings change only restarts the private service when its inputs change.
	for _, r := range roots {
		o.dbs = append(o.dbs, seekDB(o.dir, r))
	}
	key := fmt.Sprintf("%q/%q/%q/%q/%q/%q/%q/%q/%d", o.dbs, o.roots, o.exclude, o.skip, o.walkSkip, o.formats, o.profileJSON, retained, o.budget)
	changed := key != e.walkKey || len(resetContent)+len(reindex) > 0
	if !changed && e.walk == nil && (len(roots) == 0 || len(e.walkFailures) == len(roots)) {
		return response{}, nil
	}
	if !changed && e.walk != nil {
		probe, cancel := context.WithTimeout(ctx, 6*time.Second)
		info, err := e.walk.call(probe, request{Command: "info", MenuResume: activate})
		cancel()
		if err == nil {
			return info, nil
		}
		if ctx.Err() != nil {
			return info, ctx.Err()
		}
		if info.PID == e.walk.pid && !info.OK {
			return e.repairWalk(ctx, roots, o, err)
		}
		select {
		case <-e.walk.done:
		default:
			return info, err
		}
	}

	e.walk.stop()
	e.walk = nil
	e.walkKey = ""
	e.walkFailures = make(map[string]error)
	e.walkChecked = false
	if err := e.cleanDatabases(roots, retained, resetContent, o.roots); err != nil {
		return response{}, err
	}
	info, err := e.launchWalk(ctx, roots, o, reindex)
	if ctx.Err() != nil {
		return info, ctx.Err()
	}
	e.walkKey = key
	if err != nil && e.walk != nil && info.PID == e.walk.pid && !info.OK {
		return e.repairWalk(ctx, roots, o, err)
	}
	return info, err
}

// A corrupt DB prevents seekfs from opening *any* of the requested DBs.
// Diagnose through its own reader on explicit load errors only. No duplicate
// reads on normal starts and no periodic rebuild loop on persistent errors.
func (e *Engine) repairWalk(ctx context.Context, roots []string, o serviceOptions, original error) (response, error) {
	if e.walkChecked {
		return response{}, original
	}
	e.walkChecked = true
	var broken []string
	for i, dir := range roots {
		if e.walkFailures[dir] != nil {
			continue
		}
		err := o.command(ctx, "info", "-db", o.dbs[i], "-json").Run()
		if ctx.Err() != nil {
			e.walkChecked = false
			return response{}, ctx.Err()
		}
		if err != nil {
			var failed *exec.ExitError
			if !errors.As(err, &failed) {
				return response{}, err
			}
			broken = append(broken, dir)
		}
	}
	if len(broken) == 0 {
		return response{}, original
	}
	e.walk.stop()
	e.walk = nil
	return e.launchWalk(ctx, roots, o, broken)
}

func (e *Engine) launchWalk(ctx context.Context, roots []string, o serviceOptions, reindex []string) (response, error) {
	dbs := o.dbs
	o.dbs = nil
	for i, dir := range roots {
		if err := ctx.Err(); err != nil {
			return response{}, err
		}
		db := dbs[i]
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			e.walkFailures[dir] = fmt.Errorf("seekfs: directory unavailable: %s", dir)
			continue
		}
		if stat, err := os.Stat(db); err == nil && stat.Size() > 0 && !overlaps(dir, reindex) {
			o.cached = append(o.cached, filepath.Base(db))
		} else if err := o.command(ctx, "index", "-root", dir, "-db", db).Run(); err != nil {
			if ctx.Err() != nil {
				return response{}, ctx.Err()
			}
			e.walkFailures[dir] = fmt.Errorf("seekfs index: %w", err)
			continue
		}
		delete(e.walkFailures, dir)
		o.dbs = append(o.dbs, db)
	}
	if len(o.dbs) == 0 {
		return response{}, nil
	}
	var err error
	e.walk, err = startService(e.ctx, o)
	if err != nil {
		return response{}, err
	}
	return e.walk.info(ctx)
}
