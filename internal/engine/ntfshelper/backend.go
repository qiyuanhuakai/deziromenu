package ntfshelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// CallerSession represents the verified OS security identity of a connected IPC caller
// (obtained from real Windows ImpersonateNamedPipeClient + thread token, NEVER client parameters; AC-SEC-03).
type CallerSession interface {
	CallerID() string
	// CanEnumerateDir verifies under the caller's actual OS security token that the caller
	// has directory listing / traverse access to dirPath (NEVER returns true for unauthorized paths).
	CanEnumerateDir(dirPath string) bool
	Close() error
}

// CallerAuthConn is a net.Conn that can authenticate its connected OS caller token.
type CallerAuthConn interface {
	net.Conn
	AuthenticateCaller() (CallerSession, error)
}

// VolumeBackend abstracts NTFS MFT/USN enumeration and journal reading so both real Windows volumes
// and deterministic synthetic volumes in unit tests exercise the exact same authorization & replay pipeline.
type VolumeBackend interface {
	IsElevated() bool
	EnumRoot(
		ctx context.Context,
		volume string,
		rootPath string,
		excludePaths []string,
		batchSize int,
		caller CallerSession,
		cache *BoundedFRNCache,
		emit func(EnumRootBatch) error,
	) error
	ReadJournal(
		ctx context.Context,
		volume string,
		rootPath string,
		journalID uint64,
		startUSN int64,
		maxRecords int,
		caller CallerSession,
		cache *BoundedFRNCache,
	) (ReadJournalResult, error)
}

// ServerOptions configures the minimal NTFS metadata-only helper server (Spec IDX-005).
type ServerOptions struct {
	PipeName         string
	Listener         net.Listener  // Optional injectable listener (defaults to Windows Named Pipe on Windows)
	Backend          VolumeBackend // Optional injectable volume backend (defaults to real Windows NTFS backend)
	FRNCacheCapacity int
	// FallbackAuthorizer is used ONLY when tests supply an in-memory net.Pipe listener without a Windows pipe handle.
	FallbackAuthorizer func(net.Conn) (CallerSession, error)
}

// HelperServer serves ONLY the 5 metadata-only methods (hello, enum_root, read_journal, cancel, status).
// Every other operation (exec, content read, app launch, full-volume dump) is explicitly rejected (AC-SEC-03).
type HelperServer struct {
	opts       ServerOptions
	listener   net.Listener
	backend    VolumeBackend
	frnCache   *BoundedFRNCache
	startedAt  time.Time
	stopping   atomic.Bool
	activeStr  atomic.Int32
	closeOnce  sync.Once
	wg         sync.WaitGroup
}

// NewHelperServer creates a minimal metadata-only NTFS helper server.
func NewHelperServer(opts ServerOptions) (*HelperServer, error) {
	if opts.PipeName == "" {
		opts.PipeName = DefaultPipeName
	}
	if opts.FRNCacheCapacity <= 0 {
		opts.FRNCacheCapacity = DefaultFRNCacheCapacity
	}
	ln := opts.Listener
	if ln == nil {
		var err error
		ln, err = ListenHelperPipe(opts.PipeName)
		if err != nil {
			return nil, err
		}
	}
	backend := opts.Backend
	if backend == nil {
		backend = NewDefaultVolumeBackend()
	}
	return &HelperServer{
		opts:      opts,
		listener:  ln,
		backend:   backend,
		frnCache:  NewBoundedFRNCache(opts.FRNCacheCapacity),
		startedAt: time.Now().UTC(),
	}, nil
}

// Serve accepts helper IPC connections until ctx is cancelled or Close is called.
func (s *HelperServer) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = s.Close()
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
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(conn)
		}()
	}
}

// Close stops accepting new connections and waits for active streams to exit.
func (s *HelperServer) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.stopping.Store(true)
		err = s.listener.Close()
	})
	return err
}

// StatusSnapshot returns bounded helper runtime metrics without exposing any indexed filenames.
func (s *HelperServer) StatusSnapshot() HelperStatus {
	elevated := s.backend.IsElevated()
	reason := ""
	if !elevated {
		reason = "helper is running without elevation; raw NTFS volume access requires Administrator/SYSTEM privilege"
	}
	return HelperStatus{
		ProtocolVersion:  HelperProtocolVersion,
		AppVersion:       model.AppVersion,
		Installed:        true,
		Running:          !s.stopping.Load(),
		Available:        !s.stopping.Load() && elevated,
		Elevated:         elevated,
		ActiveStreams:    int(s.activeStr.Load()),
		FRNCacheEntries:  s.frnCache.Len(),
		FRNCacheCapacity: s.frnCache.Capacity(),
		UptimeSec:        int64(time.Since(s.startedAt).Seconds()),
		Reason:           reason,
		AllowedMethods:   []string{MethodHello, MethodEnumRoot, MethodReadJournal, MethodCancel, MethodStatus},
	}
}

func (s *HelperServer) handleConn(conn net.Conn) {
	defer conn.Close()

	var writeMu sync.Mutex
	sendFrame := func(f HelperFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return WriteHelperFrame(conn, f)
	}
	sendErr := func(id string, code model.ErrorCode, msg string) {
		_ = sendFrame(HelperFrame{
			V:     HelperProtocolVersion,
			ID:    id,
			Done:  true,
			Error: model.NewError(code, msg),
		})
	}

	var caller CallerSession
	defer func() {
		if caller != nil {
			_ = caller.Close()
		}
	}()
	// Authenticate caller from real OS pipe token AFTER the first frame has been read
	// (required by Win32 ImpersonateNamedPipeClient, which requires >=1 byte read on the pipe; AC-SEC-03).
	ensureCaller := func() error {
		if caller != nil {
			return nil
		}
		var err error
		if ac, ok := conn.(CallerAuthConn); ok {
			caller, err = ac.AuthenticateCaller()
		} else if s.opts.FallbackAuthorizer != nil {
			caller, err = s.opts.FallbackAuthorizer(conn)
		} else {
			err = ErrCallerUnauthorized
		}
		if err != nil || caller == nil {
			return ErrCallerUnauthorized
		}
		return nil
	}

	var streamMu sync.Mutex
	streams := make(map[string]context.CancelFunc)
	var connWG sync.WaitGroup
	defer func() {
		streamMu.Lock()
		for _, fn := range streams {
			fn()
		}
		streamMu.Unlock()
		connWG.Wait()
	}()

	fr := NewHelperFrameReader(conn)
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			sendErr("frame", model.ErrInvalidQuery, err.Error())
			return
		}
		if err := ensureCaller(); err != nil {
			sendErr(f.ID, model.ErrPermissionDenied, "caller token authentication failed")
			return
		}
		if f.V != HelperProtocolVersion {
			sendErr(f.ID, model.ErrProtocolMismatch, fmt.Sprintf("helper protocol v%d incompatible with v%d", f.V, HelperProtocolVersion))
			continue
		}

		// STRICT ALLOWLIST ENFORCEMENT (Spec IDX-005, AC-SEC-03):
		// Reject any arbitrary command, content read, snippet, launch, or unlisted method immediately!
		if !IsAllowedMethod(f.Method) {
			sendErr(f.ID, model.ErrActionUnsupported, fmt.Sprintf("%v: method %q is not permitted", ErrForbiddenMethod, f.Method))
			continue
		}

		switch f.Method {
		case MethodHello:
			res, _ := json.Marshal(HelloResult{
				ProtocolVersion:  HelperProtocolVersion,
				AppVersion:       model.AppVersion,
				Elevated:         s.backend.IsElevated(),
				MetadataOnly:     true,
				AllowedMethods:   []string{MethodHello, MethodEnumRoot, MethodReadJournal, MethodCancel, MethodStatus},
				FRNCacheCapacity: s.frnCache.Capacity(),
			})
			_ = sendFrame(HelperFrame{V: HelperProtocolVersion, ID: f.ID, Result: res, Done: true})

		case MethodStatus:
			res, _ := json.Marshal(s.StatusSnapshot())
			_ = sendFrame(HelperFrame{V: HelperProtocolVersion, ID: f.ID, Result: res, Done: true})

		case MethodCancel:
			var p CancelParams
			_ = json.Unmarshal(f.Params, &p)
			cancelled := false
			streamMu.Lock()
			if fn, ok := streams[p.RequestID]; ok {
				fn()
				delete(streams, p.RequestID)
				cancelled = true
			}
			streamMu.Unlock()
			res, _ := json.Marshal(CancelResult{Cancelled: cancelled})
			_ = sendFrame(HelperFrame{V: HelperProtocolVersion, ID: f.ID, Result: res, Done: true})

		case MethodEnumRoot:
			var p EnumRootParams
			if err := json.Unmarshal(f.Params, &p); err != nil {
				sendErr(f.ID, model.ErrInvalidQuery, err.Error())
				continue
			}
			vol, cleanRoot, verr := ValidateRequestedRoot(p.RootPath)
			if verr != nil {
				sendErr(f.ID, model.ErrPermissionDenied, verr.Error())
				continue
			}
			// Authorize requested root under the caller's actual OS token BEFORE touching volume (AC-SEC-03)!
			if !caller.CanEnumerateDir(cleanRoot) {
				sendErr(f.ID, model.ErrPermissionDenied, fmt.Sprintf("%v: %q", ErrCallerUnauthorized, cleanRoot))
				continue
			}
			batchSize := p.BatchSize
			if batchSize <= 0 || batchSize > MaxBatchRecords {
				batchSize = MaxBatchRecords
			}

			sctx, scancel := context.WithCancel(context.Background())
			streamMu.Lock()
			streams[f.ID] = scancel
			streamMu.Unlock()

			s.activeStr.Add(1)
			connWG.Add(1)
			go func(reqID string) {
				defer connWG.Done()
				defer s.activeStr.Add(-1)
				defer func() {
					scancel()
					streamMu.Lock()
					delete(streams, reqID)
					streamMu.Unlock()
				}()

				sentFinal := false
				err := s.backend.EnumRoot(sctx, vol, cleanRoot, p.ExcludePaths, batchSize, caller, s.frnCache, func(batch EnumRootBatch) error {
					b, merr := json.Marshal(batch)
					if merr != nil {
						return merr
					}
					if batch.Done {
						sentFinal = true
					}
					return sendFrame(HelperFrame{
						V:      HelperProtocolVersion,
						ID:     reqID,
						Result: b,
						Stream: !batch.Done,
						Done:   batch.Done,
					})
				})
				if err != nil {
					code := classifyHelperErr(err)
					sendErr(reqID, code, err.Error())
				} else if !sentFinal {
					b, _ := json.Marshal(EnumRootBatch{Done: true})
					_ = sendFrame(HelperFrame{V: HelperProtocolVersion, ID: reqID, Result: b, Done: true})
				}
			}(f.ID)

		case MethodReadJournal:
			var p ReadJournalParams
			if err := json.Unmarshal(f.Params, &p); err != nil {
				sendErr(f.ID, model.ErrInvalidQuery, err.Error())
				continue
			}
			vol, cleanRoot, verr := ValidateRequestedRoot(p.RootPath)
			if verr != nil {
				sendErr(f.ID, model.ErrPermissionDenied, verr.Error())
				continue
			}
			if !caller.CanEnumerateDir(cleanRoot) {
				sendErr(f.ID, model.ErrPermissionDenied, fmt.Sprintf("%v: %q", ErrCallerUnauthorized, cleanRoot))
				continue
			}
			maxRec := p.MaxRecords
			if maxRec <= 0 || maxRec > MaxBatchRecords {
				maxRec = MaxBatchRecords
			}

			jctx, jcancel := context.WithTimeout(context.Background(), 5*time.Second)
			res, rerr := s.backend.ReadJournal(jctx, vol, cleanRoot, p.JournalID, p.StartUSN, maxRec, caller, s.frnCache)
			jcancel()
			if rerr != nil {
				sendErr(f.ID, classifyHelperErr(rerr), rerr.Error())
				continue
			}
			raw, _ := json.Marshal(res)
			_ = sendFrame(HelperFrame{V: HelperProtocolVersion, ID: f.ID, Result: raw, Done: true})
		}
	}
}

func classifyHelperErr(err error) model.ErrorCode {
	switch {
	case errors.Is(err, context.Canceled):
		return model.ErrCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return model.ErrDeadlineExceeded
	case errors.Is(err, ErrCallerUnauthorized), errors.Is(err, ErrOutOfScopeRoot), errors.Is(err, ErrJournalUnavailable):
		return model.ErrPermissionDenied
	case errors.Is(err, ErrForbiddenMethod), errors.Is(err, ErrUnsupportedPlatform), errors.Is(err, ErrNotNTFS):
		return model.ErrActionUnsupported
	default:
		return model.ErrInternal
	}
}

// HelperClient connects from the ordinary-user engine to the optional privileged NTFS metadata helper.
type HelperClient struct {
	pipeName string
	dialFn   func(ctx context.Context) (net.Conn, error)
	nextID   atomic.Uint64
}

// NewHelperClient creates a client for the optional Windows NTFS helper pipe.
func NewHelperClient(pipeName string) *HelperClient {
	if pipeName == "" {
		pipeName = DefaultPipeName
	}
	return &HelperClient{
		pipeName: pipeName,
		dialFn: func(ctx context.Context) (net.Conn, error) {
			return DialHelperPipe(ctx, pipeName)
		},
	}
}

// NewHelperClientWithDialer creates a HelperClient with an injectable dialer (for in-process tests).
func NewHelperClientWithDialer(dialFn func(ctx context.Context) (net.Conn, error)) *HelperClient {
	return &HelperClient{dialFn: dialFn}
}

// Probe checks whether the NTFS helper is installed, running, elevated, and ready without blocking.
func (c *HelperClient) Probe(ctx context.Context) HelperStatus {
	pctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()

	installed := IsHelperBinaryInstalled()
	conn, err := c.dialFn(pctx)
	if err != nil {
		reason := "NTFS privileged helper is not running; using ordinary directory walk mode"
		if errors.Is(err, ErrUnsupportedPlatform) {
			reason = "NTFS privileged acceleration is Windows-only; using ordinary directory walk mode"
			installed = false
		}
		return HelperStatus{
			ProtocolVersion: HelperProtocolVersion,
			AppVersion:      model.AppVersion,
			Installed:       installed,
			Running:         false,
			Available:       false,
			Reason:          reason,
		}
	}
	defer conn.Close()

	var st HelperStatus
	if err := c.callOnce(pctx, conn, MethodStatus, nil, &st); err != nil {
		return HelperStatus{
			ProtocolVersion: HelperProtocolVersion,
			AppVersion:      model.AppVersion,
			Installed:       installed,
			Running:         false,
			Available:       false,
			Reason:          fmt.Sprintf("helper status probe failed: %v", err),
		}
	}
	return st
}

// CallRaw invokes an arbitrary method name (used by AC-SEC-03 security tests to prove forbidden operations are rejected).
func (c *HelperClient) CallRaw(ctx context.Context, method string, params any) (HelperFrame, error) {
	conn, err := c.dialFn(ctx)
	if err != nil {
		return HelperFrame{}, err
	}
	defer conn.Close()

	reqID := fmt.Sprintf("h-%d", c.nextID.Add(1))
	var raw json.RawMessage
	if params != nil {
		raw, err = json.Marshal(params)
		if err != nil {
			return HelperFrame{}, err
		}
	}
	if err := WriteHelperFrame(conn, HelperFrame{
		V:      HelperProtocolVersion,
		ID:     reqID,
		Method: method,
		Params: raw,
	}); err != nil {
		return HelperFrame{}, err
	}
	fr := NewHelperFrameReader(conn)
	return fr.ReadFrame()
}

// EnumRoot streams authorized metadata batches for rootPath from the helper, propagating ctx cancellation.
func (c *HelperClient) EnumRoot(ctx context.Context, params EnumRootParams, onBatch func(EnumRootBatch) error) error {
	conn, err := c.dialFn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	reqID := fmt.Sprintf("enum-%d", c.nextID.Add(1))
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if err := WriteHelperFrame(conn, HelperFrame{
		V:      HelperProtocolVersion,
		ID:     reqID,
		Method: MethodEnumRoot,
		Params: raw,
	}); err != nil {
		return err
	}

	// Propagate cancellation to helper immediately.
	doneCh := make(chan struct{})
	defer close(doneCh)
	go func() {
		select {
		case <-ctx.Done():
			cRaw, _ := json.Marshal(CancelParams{RequestID: reqID})
			_ = WriteHelperFrame(conn, HelperFrame{
				V:      HelperProtocolVersion,
				ID:     reqID + "-cancel",
				Method: MethodCancel,
				Params: cRaw,
			})
			_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		case <-doneCh:
		}
	}()

	fr := NewHelperFrameReader(conn)
	for {
		f, rerr := fr.ReadFrame()
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return rerr
		}
		if f.ID != reqID {
			continue
		}
		if f.Error != nil {
			return f.Error
		}
		var batch EnumRootBatch
		if len(f.Result) > 0 {
			if uerr := json.Unmarshal(f.Result, &batch); uerr != nil {
				return uerr
			}
			if onBatch != nil {
				if cerr := onBatch(batch); cerr != nil {
					return cerr
				}
			}
		}
		if f.Done || batch.Done {
			return nil
		}
	}
}

// ReadJournal fetches authorized USN journal deltas since (JournalID, StartUSN).
func (c *HelperClient) ReadJournal(ctx context.Context, params ReadJournalParams) (ReadJournalResult, error) {
	conn, err := c.dialFn(ctx)
	if err != nil {
		return ReadJournalResult{}, err
	}
	defer conn.Close()
	var out ReadJournalResult
	if err := c.callOnce(ctx, conn, MethodReadJournal, params, &out); err != nil {
		return ReadJournalResult{}, err
	}
	return out, nil
}

func (c *HelperClient) callOnce(ctx context.Context, conn net.Conn, method string, params any, dst any) error {
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	reqID := fmt.Sprintf("h-%d", c.nextID.Add(1))
	var raw json.RawMessage
	if params != nil {
		var err error
		raw, err = json.Marshal(params)
		if err != nil {
			return err
		}
	}
	if err := WriteHelperFrame(conn, HelperFrame{
		V:      HelperProtocolVersion,
		ID:     reqID,
		Method: method,
		Params: raw,
	}); err != nil {
		return err
	}
	fr := NewHelperFrameReader(conn)
	f, err := fr.ReadFrame()
	if err != nil {
		return err
	}
	if f.Error != nil {
		return f.Error
	}
	if dst != nil && len(f.Result) > 0 {
		return json.Unmarshal(f.Result, dst)
	}
	return nil
}
