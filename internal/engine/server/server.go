package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

const (
	defaultMaxClients          = 32
	defaultMaxConcurrentSearch = 16
	defaultClientWriteQueue    = 128
	defaultMaxSubsPerClient    = 4
)

// Engine is the user-facing protocol boundary. Only the Linux binary links
// the local indexer. Windows adapts seekfs's resident JSON service.
type Engine interface {
	InstanceID() string
	OwnerMode() model.OwnerMode
	StartedAt() time.Time
	EventSeq() uint64
	Subscribe(uint64) (string, <-chan protocol.EngineEvent, uint64, bool)
	Unsubscribe(string) bool
	Capabilities() model.EngineCapabilities
	DiagnosticsSummary(bool) model.DiagnosticsSummary
	ListSources() protocol.SourcesListResult
	IndexStatus(string) protocol.IndexStatusResult
	AddSource(protocol.SourcesAddParams) (protocol.SourcesAddResult, error)
	UpdateSource(protocol.SourcesUpdateParams) (protocol.SourcesUpdateResult, error)
	RemoveSource(string) (protocol.SourcesRemoveResult, error)
	PauseIndex(string) protocol.IndexControlResult
	ResumeIndex(string) protocol.IndexControlResult
	RebuildIndex(string, string) protocol.IndexControlResult
	ConfigureContent(protocol.ContentConfigureParams) (protocol.ContentConfigureResult, error)
	ClearContent(string) (protocol.ContentClearResult, error)
	TrimMemoryWithParams(context.Context, protocol.MemoryTrimParams) (*protocol.MemoryTrimResult, error)
	Search(context.Context, model.SearchRequest) model.SearchBatch
	Close() error
}

// Options configures the user-private IPC server.
type Options struct {
	IPCAddress          string
	Engine              Engine
	MaxClients          int
	MaxConcurrentSearch int
	OnStopRequested     func(reason string)
}

// Server serves the versioned multiplexed JSONL protocol over user-private OS IPC
// (Windows Named Pipe with current-user DACL / Linux 0600 UDS in 0700 dir with SO_PEERCRED).
type Server struct {
	opts     Options
	engine   Engine
	listener platform.IPCListener

	searchSem chan struct{}

	mu       sync.Mutex
	clients  map[*clientConn]struct{}
	stopping atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// New creates and starts listening on the user-private IPC endpoint.
func New(opts Options) (*Server, error) {
	if opts.Engine == nil {
		return nil, fmt.Errorf("server.New: Engine is required")
	}
	if opts.IPCAddress == "" {
		return nil, fmt.Errorf("server.New: IPCAddress is required")
	}
	if opts.MaxClients <= 0 {
		opts.MaxClients = defaultMaxClients
	}
	if opts.MaxConcurrentSearch <= 0 {
		opts.MaxConcurrentSearch = defaultMaxConcurrentSearch
	}

	ln, err := platform.ListenIPC(opts.IPCAddress)
	if err != nil {
		return nil, err
	}

	return &Server{
		opts:      opts,
		engine:    opts.Engine,
		listener:  ln,
		searchSem: make(chan struct{}, opts.MaxConcurrentSearch),
		clients:   make(map[*clientConn]struct{}),
		stopCh:    make(chan struct{}),
	}, nil
}

// Address returns the active IPC address.
func (s *Server) Address() string { return s.listener.IPCAddress() }

// StopCh is closed when a graceful shutdown is triggered (e.g., via owner-authorized daemon.stop).
func (s *Server) StopCh() <-chan struct{} { return s.stopCh }

// Serve accepts connections until ctx is cancelled or Shutdown is called.
func (s *Server) Serve(ctx context.Context) error {
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Shutdown("context_cancelled")
		case <-s.stopCh:
		}
	}()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if s.stopping.Load() || errors.Is(err, net.ErrClosed) {
				s.wg.Wait()
				return nil
			}
			continue
		}

		// Verify OS peer credentials before serving any frame (Spec §13.1, §14.1, AC-SEC-01).
		if ipcConn, ok := conn.(platform.IPCConn); ok && !ipcConn.PeerVerified() {
			_ = conn.Close()
			continue
		}

		s.mu.Lock()
		if len(s.clients) >= s.opts.MaxClients || s.stopping.Load() {
			s.mu.Unlock()
			_ = protocol.WriteFrame(conn, protocol.NewErrorResponse("init", model.NewError(model.ErrRateLimited, "too many active IPC clients")))
			_ = conn.Close()
			continue
		}
		cc := newClientConn(s, conn)
		s.clients[cc] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			cc.run()
			s.mu.Lock()
			delete(s.clients, cc)
			s.mu.Unlock()
		}()
	}
}

// Shutdown broadcasts EventDaemonStopping, closes active client connections, and stops listening.
func (s *Server) Shutdown(reason string) error {
	var err error
	s.stopOnce.Do(func() {
		s.stopping.Store(true)
		errCode := model.ErrorCode("")
		if s.engine.OwnerMode() == model.OwnerModeGUI {
			errCode = model.ErrOwnerExit
		}
		evFrame, _ := protocol.NewEvent(protocol.EventDaemonStopping, s.engine.EventSeq()+1, protocol.DaemonStoppingEvent{
			Reason:    reason,
			OwnerMode: s.engine.OwnerMode(),
			ErrorCode: errCode,
		})

		s.mu.Lock()
		clients := make([]*clientConn, 0, len(s.clients))
		for c := range s.clients {
			clients = append(clients, c)
		}
		s.mu.Unlock()

		for _, c := range clients {
			c.trySend(evFrame)
			c.close()
		}
		err = s.listener.Close()
		close(s.stopCh)
	})
	return err
}

type activeSearch struct {
	reqID    string
	querySeq uint64
	scope    model.SearchScope
	cancel   context.CancelFunc
}

type clientConn struct {
	server  *Server
	conn    net.Conn
	writeCh chan protocol.Frame
	done    chan struct{}
	once    sync.Once
	wg      sync.WaitGroup

	mu        sync.Mutex
	idleTimer *time.Timer
	idleID    string
	searches  map[string]*activeSearch // keyed by request_id
	subs      map[string]context.CancelFunc
}

func newClientConn(s *Server, conn net.Conn) *clientConn {
	return &clientConn{
		server:   s,
		conn:     conn,
		writeCh:  make(chan protocol.Frame, defaultClientWriteQueue),
		done:     make(chan struct{}),
		searches: make(map[string]*activeSearch),
		subs:     make(map[string]context.CancelFunc),
	}
}

func (c *clientConn) trySend(f protocol.Frame) bool {
	select {
	case <-c.done:
		return false
	case c.writeCh <- f:
		return true
	default:
		return false
	}
}

func (c *clientConn) sendResponse(id string, result any) {
	f, err := protocol.NewResponse(id, result)
	if err != nil {
		c.sendError(id, model.NewError(model.ErrInternal, err.Error()))
		return
	}
	c.trySend(f)
}

func (c *clientConn) sendError(id string, appErr *model.AppError) {
	c.trySend(protocol.NewErrorResponse(id, appErr))
}

func (c *clientConn) close() {
	c.once.Do(func() {
		close(c.done)
		c.mu.Lock()
		c.cancelIdleLocked()
		for _, as := range c.searches {
			as.cancel()
		}
		c.searches = make(map[string]*activeSearch)
		for subID, cancelFn := range c.subs {
			cancelFn()
			c.server.engine.Unsubscribe(subID)
		}
		c.subs = make(map[string]context.CancelFunc)
		c.mu.Unlock()
		_ = c.conn.Close()
	})
}

func (c *clientConn) run() {
	defer c.close()

	// Dedicated writer goroutine enforces serialized framed writes with bounded buffer (Spec §13.1).
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-c.done:
				return
			case f := <-c.writeCh:
				_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := protocol.WriteFrame(c.conn, f); err != nil {
					c.close()
					return
				}
			}
		}
	}()

	reader := protocol.NewFrameReader(c.conn)
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				break
			}
			if errors.Is(err, protocol.ErrFrameTooLarge) {
				c.sendError("frame", model.NewError(model.ErrInvalidQuery, "frame exceeds 1 MiB limit"))
				break
			}
			var appErr *model.AppError
			if errors.As(err, &appErr) {
				c.sendError("frame", appErr)
				continue
			}
			break
		}
		if frame.Kind() != protocol.FrameRequest {
			continue
		}
		c.dispatch(frame)
	}

	c.close()
	c.wg.Wait()
	<-writerDone
}

func (c *clientConn) dispatch(f protocol.Frame) {
	switch f.Method {
	case protocol.MethodHello:
		var p protocol.HelloParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		if p.ProtocolVersion != 0 && p.ProtocolVersion != protocol.Version {
			c.sendError(f.ID, model.NewError(model.ErrProtocolMismatch, fmt.Sprintf("client protocol v%d incompatible with engine v%d", p.ProtocolVersion, protocol.Version)))
			return
		}
		eng := c.server.engine
		statusRes := eng.IndexStatus("")
		c.sendResponse(f.ID, protocol.HelloResult{
			ProtocolVersion: protocol.Version,
			Version:         model.CurrentVersionInfo(),
			InstanceID:      eng.InstanceID(),
			OwnerMode:       eng.OwnerMode(),
			StartedAt:       eng.StartedAt(),
			Capabilities:    eng.Capabilities(),
			Sources:         statusRes.Statuses,
			EventSeq:        statusRes.EventSeq,
		})

	case protocol.MethodSearch:
		var p protocol.SearchParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		req := p.ToSearchRequest(f.ID)
		c.handleSearch(req)

	case protocol.MethodCancel:
		var p protocol.CancelParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		cancelled := c.cancelRequests(p.RequestID, p.QuerySequence)
		c.sendResponse(f.ID, protocol.CancelResult{Cancelled: cancelled})

	case protocol.MethodSourcesList:
		c.sendResponse(f.ID, c.server.engine.ListSources())

	case protocol.MethodSourcesAdd:
		var p protocol.SourcesAddParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		res, err := c.server.engine.AddSource(p)
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodSourcesUpdate:
		var p protocol.SourcesUpdateParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		res, err := c.server.engine.UpdateSource(p)
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodSourcesRemove:
		var p protocol.SourcesRemoveParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		res, err := c.server.engine.RemoveSource(p.SourceID)
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodIndexStatus:
		var p protocol.IndexStatusParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		c.sendResponse(f.ID, c.server.engine.IndexStatus(p.SourceID))

	case protocol.MethodIndexPause:
		var p protocol.IndexControlParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		c.sendResponse(f.ID, c.server.engine.PauseIndex(p.SourceID))

	case protocol.MethodIndexResume:
		var p protocol.IndexControlParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		c.sendResponse(f.ID, c.server.engine.ResumeIndex(p.SourceID))

	case protocol.MethodIndexRebuild:
		var p protocol.IndexControlParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		c.sendResponse(f.ID, c.server.engine.RebuildIndex(p.SourceID, p.Scope))

	case protocol.MethodContentConfigure:
		var p protocol.ContentConfigureParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		res, err := c.server.engine.ConfigureContent(p)
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodContentClear:
		var p protocol.ContentClearParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		res, err := c.server.engine.ClearContent(p.SourceID)
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodDiagnosticsSummary:
		var p protocol.DiagnosticsSummaryParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		summary := c.server.engine.DiagnosticsSummary(p.IncludeUnsanitized)
		c.sendResponse(f.ID, protocol.DiagnosticsSummaryResult{Summary: summary})

	case protocol.MethodMemoryTrim:
		var p protocol.MemoryTrimParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		var delay time.Duration
		unload := p.ReleaseWorkers
		if p.ReleaseAfterMS != 0 {
			if runtime.GOOS != "windows" || !p.PanelHidden || p.TrimWorkingSet || p.ClearCaches || p.ReleaseAfterMS < 1 || p.ReleaseAfterMS > model.MaxIdleSeconds*1000 {
				c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, "invalid standby delay"))
				return
			}
			delay = time.Duration(p.ReleaseAfterMS) * time.Millisecond
			p.ReleaseWorkers = false
			p.ReleaseAfterMS = 0
		}
		if p.PanelHidden {
			c.mu.Lock()
			c.cancelIdleLocked()
			c.mu.Unlock()
		}
		tctx, tcancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := c.server.engine.TrimMemoryWithParams(tctx, p)
		tcancel()
		if err != nil {
			c.sendError(f.ID, toAppError(err))
			return
		}
		if delay > 0 && res != nil && c.scheduleIdle(f.ID, delay, unload) {
			res.ReleaseID = f.ID
		}
		c.sendResponse(f.ID, res)

	case protocol.MethodDaemonStop:
		var p protocol.DaemonStopParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		// Peer credentials were already verified at Accept(); ordinary user owner can stop their own instance (Spec §13.3, §14.1, AC-SEC-02).
		c.sendResponse(f.ID, protocol.DaemonStopResult{
			Accepted:            true,
			CheckpointCommitted: true,
		})
		go func() {
			time.Sleep(25 * time.Millisecond)
			if c.server.opts.OnStopRequested != nil {
				c.server.opts.OnStopRequested(p.Reason)
			}
			_ = c.server.Shutdown(p.Reason)
		}()

	case protocol.MethodSubscribe:
		var p protocol.SubscribeParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		c.handleSubscribe(f.ID, p)

	case protocol.MethodUnsubscribe:
		var p protocol.UnsubscribeParams
		if err := f.UnmarshalParams(&p); err != nil {
			c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, err.Error()))
			return
		}
		removed := c.removeSub(p.SubscriptionID)
		c.sendResponse(f.ID, protocol.UnsubscribeResult{Removed: removed})

	default:
		c.sendError(f.ID, model.NewError(model.ErrInvalidQuery, fmt.Sprintf("unknown IPC method %q", f.Method)))
	}
}

// A plan belongs to this connection alone. The first request pauses the
// workers without releasing their caches. The timer sends no further IPC
// to the hidden launcher and is retired with the connection.
func (c *clientConn) scheduleIdle(id string, delay time.Duration, unload bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return false
	default:
	}
	c.idleID = id
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.idleTimer != timer {
			return
		}
		c.idleTimer = nil
		c.idleID = ""
		// Windows only queues standby here. The engine rechecks searches,
		// builds and worker acknowledgements before doing the actual trim.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = c.server.engine.TrimMemoryWithParams(ctx, protocol.MemoryTrimParams{
			PanelHidden: true, ClearCaches: true, TrimWorkingSet: true, ReleaseWorkers: unload,
		})
	})
	c.idleTimer = timer
	return true
}

func (c *clientConn) cancelIdleLocked() {
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
		c.idleID = ""
	}
}

func (c *clientConn) handleSearch(req model.SearchRequest) {
	// Per Spec §15.2: at most 1 active interactive query per provider/scope per client — supersede old query automatically!
	qctx, qcancel := context.WithCancel(context.Background())

	c.mu.Lock()
	if !req.Background {
		c.cancelIdleLocked()
	}
	for id, prev := range c.searches {
		if prev.scope == req.Scope && (req.QuerySequence == 0 || prev.querySeq <= req.QuerySequence) {
			prev.cancel()
			delete(c.searches, id)
		}
	}
	c.searches[req.RequestID] = &activeSearch{
		reqID:    req.RequestID,
		querySeq: req.QuerySequence,
		scope:    req.Scope,
		cancel:   qcancel,
	}
	c.mu.Unlock()

	select {
	case c.server.searchSem <- struct{}{}:
	default:
		qcancel()
		c.mu.Lock()
		delete(c.searches, req.RequestID)
		c.mu.Unlock()
		c.sendError(req.RequestID, model.NewError(model.ErrRateLimited, "too many concurrent searches in progress"))
		return
	}

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() { <-c.server.searchSem }()
		defer func() {
			qcancel()
			c.mu.Lock()
			delete(c.searches, req.RequestID)
			c.mu.Unlock()
		}()

		batch := c.server.engine.Search(qctx, req)
		c.sendResponse(req.RequestID, batch)
	}()
}

func (c *clientConn) cancelRequests(reqID string, querySeq uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cancelled := false
	if reqID != "" && c.idleID == reqID {
		c.cancelIdleLocked()
		cancelled = true
	}
	for id, as := range c.searches {
		if (reqID != "" && id == reqID) || (querySeq != 0 && as.querySeq == querySeq) {
			as.cancel()
			delete(c.searches, id)
			cancelled = true
		}
	}
	return cancelled
}

func (c *clientConn) handleSubscribe(reqID string, p protocol.SubscribeParams) {
	c.mu.Lock()
	if len(c.subs) >= defaultMaxSubsPerClient {
		c.mu.Unlock()
		c.sendError(reqID, model.NewError(model.ErrRateLimited, "maximum subscriptions per client exceeded"))
		return
	}
	subID, ch, curSeq, resync := c.server.engine.Subscribe(p.LastSeq)
	subCtx, subCancel := context.WithCancel(context.Background())
	c.subs[subID] = subCancel
	c.mu.Unlock()

	topicFilter := make(map[string]struct{}, len(p.Topics))
	for _, t := range p.Topics {
		topicFilter[t] = struct{}{}
	}

	c.sendResponse(reqID, protocol.SubscribeResult{
		SubscriptionID: subID,
		CurrentSeq:     curSeq,
		ResyncRequired: resync,
	})

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		for {
			select {
			case <-c.done:
				return
			case <-subCtx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if len(topicFilter) > 0 {
					if _, want := topicFilter[ev.Topic]; !want {
						continue
					}
				}
				f, err := protocol.NewEvent(ev.Topic, ev.Seq, ev.Payload)
				if err != nil {
					continue
				}
				c.trySend(f)
			}
		}
	}()
}

func (c *clientConn) removeSub(subID string) bool {
	c.mu.Lock()
	cancelFn, ok := c.subs[subID]
	if ok {
		delete(c.subs, subID)
	}
	c.mu.Unlock()
	if ok {
		cancelFn()
		c.server.engine.Unsubscribe(subID)
		return true
	}
	return false
}

func toAppError(err error) *model.AppError {
	if err == nil {
		return nil
	}
	var ae *model.AppError
	if errors.As(err, &ae) {
		return ae
	}
	return model.NewError(model.ErrInternal, err.Error())
}
