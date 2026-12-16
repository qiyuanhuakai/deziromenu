package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

const (
	initialBackoff = 100 * time.Millisecond
	maxBackoff     = 5 * time.Second
)

// Options configures a resilient multiplexed IPC client for DeziroMenu.
type Options struct {
	IPCAddress    string
	ClientName    string
	ClientVersion string
	// AutoStart, if set, is invoked once when initial dial fails to spawn the local daemon.
	AutoStart func(ctx context.Context) error
}

// Client implements the versioned multiplexed JSONL protocol v1 with bounded reconnect backoff,
// request cancellation, instance-ID fencing, and event sequence resync (Spec §13.1, §13.4).
// It directly satisfies internal/appcore.EngineClient.
type Client struct {
	opts Options

	connectMu    sync.Mutex
	mu           sync.Mutex
	conn         platform.IPCConn
	writeMu      sync.Mutex
	pending      map[string]chan protocol.Frame
	disconnected chan struct{}
	eventHooks   map[uint64]func(protocol.Frame)
	nextHookID   uint64
	lastEventSeq atomic.Uint64
	instanceID   string
	hello        *protocol.HelloResult
	closed       atomic.Bool
	nextReqID    atomic.Uint64
	backoff      time.Duration
}

// New creates a new IPC Client (connection is established lazily on first RPC or via Connect).
func New(opts Options) *Client {
	if opts.ClientName == "" {
		opts.ClientName = "deziromenu-client"
	}
	if opts.ClientVersion == "" {
		opts.ClientVersion = model.AppVersion
	}
	return &Client{
		opts:       opts,
		pending:    make(map[string]chan protocol.Frame),
		eventHooks: make(map[uint64]func(protocol.Frame)),
		backoff:    initialBackoff,
	}
}

// Connect dials the engine IPC endpoint (invoking AutoStart if configured) and performs the protocol v1 handshake.
func (c *Client) Connect(ctx context.Context) (*protocol.HelloResult, error) {
	if c.closed.Load() {
		return nil, model.NewError(model.ErrBackendUnavailable, "client is closed")
	}

	c.mu.Lock()
	if c.conn != nil && c.hello != nil {
		h := *c.hello
		c.mu.Unlock()
		return &h, nil
	}
	c.mu.Unlock()

	c.connectMu.Lock()
	defer c.connectMu.Unlock()

	if c.closed.Load() {
		return nil, model.NewError(model.ErrBackendUnavailable, "client is closed")
	}
	c.mu.Lock()
	if c.conn != nil && c.hello != nil {
		h := *c.hello
		c.mu.Unlock()
		return &h, nil
	}
	c.mu.Unlock()

	conn, err := platform.DialIPC(ctx, c.opts.IPCAddress)
	if err != nil && c.opts.AutoStart != nil {
		if startErr := c.opts.AutoStart(ctx); startErr == nil {
			// Bounded retry wait for newly started daemon to open IPC listener.
			delay := initialBackoff
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				conn, err = platform.DialIPC(ctx, c.opts.IPCAddress)
				if err == nil {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(delay):
				}
				delay *= 2
				if delay > 500*time.Millisecond {
					delay = 500 * time.Millisecond
				}
			}
		}
	}
	if err != nil {
		return nil, model.NewError(model.ErrBackendUnavailable, fmt.Sprintf("connect to engine %q: %v", c.opts.IPCAddress, err))
	}

	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		_ = conn.Close()
		return nil, model.NewError(model.ErrBackendUnavailable, "client is closed")
	}
	c.conn = conn
	c.disconnected = make(chan struct{})
	c.backoff = initialBackoff
	c.mu.Unlock()

	go c.readLoop(conn)

	var helloRes protocol.HelloResult
	if err := c.call(ctx, protocol.MethodHello, protocol.HelloParams{
		ClientName:      c.opts.ClientName,
		ClientVersion:   c.opts.ClientVersion,
		ProtocolVersion: protocol.Version,
	}, &helloRes); err != nil {
		c.dropConn(conn)
		return nil, err
	}

	c.mu.Lock()
	c.instanceID = helloRes.InstanceID
	cp := helloRes
	c.hello = &cp
	c.mu.Unlock()
	c.lastEventSeq.Store(helloRes.EventSeq)
	return &helloRes, nil
}

// ReconnectBackoff sleeps for the next bounded reconnect interval (100ms..5s) respecting ctx (Spec §13.4).
func (c *Client) ReconnectBackoff(ctx context.Context) error {
	c.mu.Lock()
	d := c.backoff
	if d <= 0 {
		d = initialBackoff
	}
	next := d * 2
	if next > maxBackoff {
		next = maxBackoff
	}
	c.backoff = next
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// InstanceID returns the instance ID of the currently connected engine.
func (c *Client) InstanceID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.instanceID
}

// Close disconnects from the engine and wakes all waiting callers.
func (c *Client) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	c.mu.Lock()
	conn := c.conn
	if c.disconnected != nil {
		close(c.disconnected)
		c.disconnected = nil
	}
	c.conn = nil
	c.hello = nil
	pending := c.pending
	c.pending = make(map[string]chan protocol.Frame)
	c.mu.Unlock()

	for _, ch := range pending {
		close(ch)
	}
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (c *Client) dropConn(target platform.IPCConn) {
	c.mu.Lock()
	if c.conn != target {
		c.mu.Unlock()
		return
	}
	if c.disconnected != nil {
		close(c.disconnected)
		c.disconnected = nil
	}
	c.conn = nil
	c.hello = nil
	pending := c.pending
	c.pending = make(map[string]chan protocol.Frame)
	c.mu.Unlock()

	_ = target.Close()
	for _, ch := range pending {
		close(ch)
	}
}

func (c *Client) readLoop(conn platform.IPCConn) {
	defer c.dropConn(conn)
	fr := protocol.NewFrameReader(conn)
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				// Connection dropped or malformed frame; dropConn wakes waiters cleanly.
			}
			return
		}
		switch f.Kind() {
		case protocol.FrameResponse:
			c.mu.Lock()
			ch, ok := c.pending[f.ID]
			if ok {
				delete(c.pending, f.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- f
				close(ch)
			}
		case protocol.FrameEvent:
			if f.Seq > 0 {
				c.lastEventSeq.Store(f.Seq)
			}
			c.mu.Lock()
			hooks := make([]func(protocol.Frame), 0, len(c.eventHooks))
			for _, h := range c.eventHooks {
				hooks = append(hooks, h)
			}
			c.mu.Unlock()
			for _, h := range hooks {
				h(f)
			}
		}
	}
}

func (c *Client) ensureConn(ctx context.Context) error {
	c.mu.Lock()
	connected := c.conn != nil && c.hello != nil
	c.mu.Unlock()
	if connected {
		return nil
	}
	_, err := c.Connect(ctx)
	return err
}

func (c *Client) call(ctx context.Context, method string, params any, dst any) error {
	if method != protocol.MethodHello {
		if err := c.ensureConn(ctx); err != nil {
			return err
		}
	}

	return c.callConnected(ctx, method, params, dst)
}

// A hidden panel must never start a daemon just to pause, trim or cancel work.
func (c *Client) callConnected(ctx context.Context, method string, params any, dst any) error {
	reqID := fmt.Sprintf("req-%d", c.nextReqID.Add(1))
	frame, err := protocol.NewRequest(reqID, method, params)
	if err != nil {
		return err
	}

	respCh := make(chan protocol.Frame, 1)
	c.mu.Lock()
	conn := c.conn
	if conn == nil || method != protocol.MethodHello && c.hello == nil {
		c.mu.Unlock()
		return model.NewError(model.ErrBackendUnavailable, "engine connection lost")
	}
	c.pending[reqID] = respCh
	c.mu.Unlock()

	c.writeMu.Lock()
	// An obsolete pause can otherwise supersede a newer plan after a
	// rapid hide/show/hide. Nothing was sent, so no cancellation is due.
	if err := ctx.Err(); err != nil {
		c.writeMu.Unlock()
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		return requestContextError(err)
	}
	werr := protocol.WriteFrame(conn, frame)
	c.writeMu.Unlock()
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		c.dropConn(conn)
		return model.NewError(model.ErrBackendUnavailable, werr.Error())
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		// The server can arm a release just before an acknowledgement is
		// lost. Cancel by ID even in that race, as for an active search.
		trim, _ := params.(protocol.MemoryTrimParams)
		if method == protocol.MethodSearch || method == protocol.MethodMemoryTrim && trim.ReleaseAfterMS > 0 {
			go c.cancelConnected(reqID)
		}
		return requestContextError(ctx.Err())

	case resp, ok := <-respCh:
		if !ok {
			return model.NewError(model.ErrBackendUnavailable, "engine connection closed during request")
		}
		if resp.Error != nil {
			return resp.Error
		}
		if dst != nil {
			if err := resp.UnmarshalResult(dst); err != nil {
				return err
			}
		}
		return nil
	}
}

func requestContextError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return model.NewError(model.ErrDeadlineExceeded, "request deadline exceeded")
	}
	return model.NewError(model.ErrCancelled, "request cancelled")
}

// --- appcore.EngineClient implementation ---

func (c *Client) Hello(ctx context.Context) (*protocol.HelloResult, error) {
	c.mu.Lock()
	connected := c.conn != nil && c.hello != nil
	c.mu.Unlock()
	if !connected {
		return c.Connect(ctx)
	}
	// Connect caches the handshake. Explicit probes must see the current
	// capabilities, e.g. after UAC, without resetting the event cursor.
	var hello protocol.HelloResult
	if err := c.call(ctx, protocol.MethodHello, protocol.HelloParams{
		ClientName: c.opts.ClientName, ClientVersion: c.opts.ClientVersion, ProtocolVersion: protocol.Version,
	}, &hello); err != nil {
		return nil, err
	}
	return &hello, nil
}

func (c *Client) Search(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
	var out model.SearchBatch
	if err := c.call(ctx, protocol.MethodSearch, params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) cancelConnected(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_ = c.callConnected(ctx, protocol.MethodCancel, protocol.CancelParams{RequestID: id}, nil)
}

func (c *Client) Cancel(ctx context.Context, params protocol.CancelParams) error {
	var out protocol.CancelResult
	return c.callConnected(ctx, protocol.MethodCancel, params, &out)
}

func (c *Client) SourcesList(ctx context.Context) (*protocol.SourcesListResult, error) {
	var out protocol.SourcesListResult
	if err := c.call(ctx, protocol.MethodSourcesList, protocol.SourcesListParams{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SourcesAdd(ctx context.Context, params protocol.SourcesAddParams) (*protocol.SourcesAddResult, error) {
	var out protocol.SourcesAddResult
	if err := c.call(ctx, protocol.MethodSourcesAdd, params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SourcesUpdate(ctx context.Context, params protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
	var out protocol.SourcesUpdateResult
	if err := c.call(ctx, protocol.MethodSourcesUpdate, params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SourcesRemove(ctx context.Context, params protocol.SourcesRemoveParams) (*protocol.SourcesRemoveResult, error) {
	var out protocol.SourcesRemoveResult
	if err := c.call(ctx, protocol.MethodSourcesRemove, params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) IndexStatus(ctx context.Context, sourceID string) (*protocol.IndexStatusResult, error) {
	var out protocol.IndexStatusResult
	if err := c.call(ctx, protocol.MethodIndexStatus, protocol.IndexStatusParams{SourceID: sourceID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) IndexPause(ctx context.Context, sourceID string) (*protocol.IndexControlResult, error) {
	var out protocol.IndexControlResult
	if err := c.call(ctx, protocol.MethodIndexPause, protocol.IndexControlParams{SourceID: sourceID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) IndexResume(ctx context.Context, sourceID string) (*protocol.IndexControlResult, error) {
	var out protocol.IndexControlResult
	if err := c.call(ctx, protocol.MethodIndexResume, protocol.IndexControlParams{SourceID: sourceID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) IndexRebuild(ctx context.Context, sourceID string, scope string) (*protocol.IndexControlResult, error) {
	var out protocol.IndexControlResult
	if err := c.call(ctx, protocol.MethodIndexRebuild, protocol.IndexControlParams{SourceID: sourceID, Scope: scope}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ContentConfigure(ctx context.Context, params protocol.ContentConfigureParams) (*protocol.ContentConfigureResult, error) {
	var out protocol.ContentConfigureResult
	if err := c.call(ctx, protocol.MethodContentConfigure, params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ContentClear(ctx context.Context, sourceID string) (*protocol.ContentClearResult, error) {
	var out protocol.ContentClearResult
	if err := c.call(ctx, protocol.MethodContentClear, protocol.ContentClearParams{SourceID: sourceID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DiagnosticsSummary(ctx context.Context, includeUnsanitized bool) (*model.DiagnosticsSummary, error) {
	var out protocol.DiagnosticsSummaryResult
	if err := c.call(ctx, protocol.MethodDiagnosticsSummary, protocol.DiagnosticsSummaryParams{IncludeUnsanitized: includeUnsanitized}, &out); err != nil {
		return nil, err
	}
	return &out.Summary, nil
}

// A pause-only message keeps Windows indexes warm without clearing caches.
// Other backends only support trimming and interpret empty flags as trim-all.
func (c *Client) ReleaseIdle(ctx context.Context, trim, unload bool) error {
	if !trim && runtime.GOOS != "windows" {
		return nil
	}
	var out protocol.MemoryTrimResult
	return c.callConnected(ctx, protocol.MethodMemoryTrim, protocol.MemoryTrimParams{PanelHidden: true, ReleaseWorkers: trim && unload, ClearCaches: trim, TrimWorkingSet: trim}, &out)
}

func (c *Client) TrimMemory(ctx context.Context) (*protocol.MemoryTrimResult, error) {
	var out protocol.MemoryTrimResult
	if err := c.call(ctx, protocol.MethodMemoryTrim, protocol.MemoryTrimParams{
		ClearCaches:    true,
		TrimWorkingSet: true,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DaemonStop(ctx context.Context, reason string) (*protocol.DaemonStopResult, error) {
	var out protocol.DaemonStopResult
	if err := c.call(ctx, protocol.MethodDaemonStop, protocol.DaemonStopParams{Reason: reason}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Subscribe registers an event callback on the multiplexed connection and automatically unsubscribes when ctx finishes.
func (c *Client) Subscribe(ctx context.Context, lastSeq uint64, onEvent func(protocol.Frame)) (*protocol.SubscribeResult, error) {
	if err := c.ensureConn(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	done := c.disconnected
	c.mu.Unlock()
	if done == nil {
		return nil, model.NewError(model.ErrBackendUnavailable, "lost engine connection")
	}
	var hookID uint64
	if onEvent != nil {
		c.mu.Lock()
		c.nextHookID++
		hookID = c.nextHookID
		c.eventHooks[hookID] = onEvent
		c.mu.Unlock()
	}

	var out protocol.SubscribeResult
	if err := c.call(ctx, protocol.MethodSubscribe, protocol.SubscribeParams{LastSeq: lastSeq}, &out); err != nil {
		if hookID != 0 {
			c.mu.Lock()
			delete(c.eventHooks, hookID)
			c.mu.Unlock()
		}
		return nil, err
	}

	if hookID != 0 {
		go func() {
			select {
			case <-ctx.Done():
			case <-done:
			}
			c.mu.Lock()
			delete(c.eventHooks, hookID)
			c.mu.Unlock()
			select {
			case <-done:
				return
			default:
			}
			uctx, ucancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer ucancel()
			_ = c.call(uctx, protocol.MethodUnsubscribe, protocol.UnsubscribeParams{SubscriptionID: out.SubscriptionID}, nil)
		}()
	}
	out.Disconnected = done
	return &out, nil
}
