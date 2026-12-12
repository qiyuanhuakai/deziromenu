package extractor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Pool governs all content extraction across background indexing and interactive query
// verification/snippets (Spec TXT-003, TXT-004, §15.2, AC-TXT-08).
//
// Key invariants:
//   - Single shared global worker cap (default 1, hard max 2) across ALL callers.
//   - Interactive priority queue: interactive tasks always jump ahead of queued background tasks.
//   - PDF/OOXML containers run inside killable cmd/deziromenu-extractor child processes;
//     hard timeout or ctx cancellation immediately kills and reaps the child process (zero leaks).
//   - Idle worker processes automatically exit after IdleTimeout (default 30s).
type Pool struct {
	cfg     PoolConfig
	limiter *priorityLimiter

	mu          sync.Mutex
	closed      bool
	idleWorkers []*workerProc
	allWorkers  map[*workerProc]struct{}
	reqSeq      atomic.Uint64
}

type workerProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	br     *bufio.Reader
	exited chan struct{}

	killOnce sync.Once
}

func (w *workerProc) killAndWait() {
	w.killOnce.Do(func() {
		_ = w.stdin.Close()
		_ = w.stdout.Close()
		killWorkerProcess(w.cmd)
	})
	<-w.exited
}

func (w *workerProc) closeGracefulAndWait() {
	w.killOnce.Do(func() {
		_ = w.stdin.Close()
	})
	select {
	case <-w.exited:
	case <-time.After(1 * time.Second):
		_ = w.stdout.Close()
		killWorkerProcess(w.cmd)
		<-w.exited
	}
}

func (w *workerProc) isAlive() bool {
	select {
	case <-w.exited:
		return false
	default:
		return true
	}
}

// NewPool creates a shared global extractor worker pool with Spec §15.2 defaults.
func NewPool(cfg PoolConfig) *Pool {
	def := DefaultPoolConfig()
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = def.MaxWorkers
	}
	if cfg.MaxWorkers > MaxAllowedWorkers {
		cfg.MaxWorkers = MaxAllowedWorkers
	}
	if cfg.SoftTimeout <= 0 {
		cfg.SoftTimeout = def.SoftTimeout
	}
	if cfg.HardTimeout <= 0 {
		cfg.HardTimeout = def.HardTimeout
	}
	if cfg.HardTimeout < cfg.SoftTimeout {
		cfg.HardTimeout = cfg.SoftTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = def.IdleTimeout
	}
	cfg.MaxPlainRawBytes = clampCap(cfg.MaxPlainRawBytes, def.MaxPlainRawBytes, HardMaxRawBytes)
	cfg.MaxPlainTextBytes = clampCap(cfg.MaxPlainTextBytes, def.MaxPlainTextBytes, HardMaxTextBytes)
	cfg.MaxContainerRawBytes = clampCap(cfg.MaxContainerRawBytes, def.MaxContainerRawBytes, HardMaxRawBytes)
	cfg.MaxContainerTextBytes = clampCap(cfg.MaxContainerTextBytes, def.MaxContainerTextBytes, HardMaxTextBytes)
	cfg.ContainerCaps = cfg.ContainerCaps.normalized()

	if cfg.WorkerBinary == "" {
		cfg.WorkerBinary = discoverWorkerBinary()
	}

	return &Pool{
		cfg:        cfg,
		limiter:    newPriorityLimiter(cfg.MaxWorkers),
		allWorkers: make(map[*workerProc]struct{}),
	}
}

// SupportedFormats returns the complete format registry for capability reporting.
func (p *Pool) SupportedFormats() []FormatSpec {
	return SupportedFormats()
}

// ModelFormatCapabilities returns model.FormatCapability entries for IPC hello responses.
func (p *Pool) ModelFormatCapabilities() []model.FormatCapability {
	return ModelFormatCapabilities()
}

// SupportedEncodings returns the list of supported directory-configurable encodings.
func (p *Pool) SupportedEncodings() []string {
	return SupportedEncodings()
}

// VerifyVersion checks handle-bound identity, metadata, and SHA-256 content fingerprint (AC-TXT-09).
func (p *Pool) VerifyVersion(ctx context.Context, path, allowedRoot string, expected FileVersionInfo) (bool, FileVersionInfo, Status, string) {
	return VerifyVersion(ctx, path, allowedRoot, expected)
}

// BuildSnippets builds up to 2 bounded (160-240 rune) highlighted snippets with verified line or page/section metadata.
func (p *Pool) BuildSnippets(res *ExtractResult, terms, phrases []string, maxSnippets int) []Snippet {
	return BuildSnippets(res, terms, phrases, maxSnippets)
}

// ActiveWorkers returns the number of live child worker processes currently managed by the pool.
func (p *Pool) ActiveWorkers() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for wp := range p.allWorkers {
		if wp.isAlive() {
			count++
		}
	}
	return count
}

// ActiveSlots returns the number of currently executing extraction tasks in the pool.
func (p *Pool) ActiveSlots() int {
	return p.limiter.Active()
}

// Close shuts down the pool, cancels queued waiters, terminates all child worker processes,
// and waits until every child process has been cleanly reaped (Spec TXT-005, AC-MEM-03).
func (p *Pool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	workers := make([]*workerProc, 0, len(p.allWorkers))
	for wp := range p.allWorkers {
		workers = append(workers, wp)
	}
	p.idleWorkers = nil
	p.mu.Unlock()

	p.limiter.Close()

	for _, wp := range workers {
		wp.killAndWait()
	}

	p.mu.Lock()
	clear(p.allWorkers)
	p.mu.Unlock()
	return nil
}

// Extract extracts searchable text from req.NativePath under global pool governance,
// handle/FD-bound verification, resource caps, and isolated container worker timeouts.
func (p *Pool) Extract(ctx context.Context, req ExtractRequest) (*ExtractResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return &ExtractResult{Status: StatusCancelled, Reason: err.Error()}, err
	}

	// Acquire global worker slot (interactive jumps ahead of background).
	if err := p.limiter.Acquire(ctx, req.Priority); err != nil {
		st := StatusCancelled
		if errors.Is(err, context.DeadlineExceeded) {
			st = StatusTimeout
		}
		return &ExtractResult{Status: st, Reason: err.Error()}, err
	}
	defer p.limiter.Release()

	// Preliminary extension check before opening: immediately reject explicitly unsupported
	// extensions (archives, media, legacy DOC/XLS/PPT, P1 formats) without reading bytes.
	ext := LowerExtension(req.NativePath)
	if ext != "" {
		if preSpec, ok := extToFormat[ext]; ok && (!preSpec.Supported || !groupAllowed(preSpec.Group, req.AllowedGroups)) {
			reason := preSpec.Notes
			if reason == "" {
				reason = "format not supported"
			}
			return &ExtractResult{
				Status:   StatusFormatUnsupported,
				Reason:   reason,
				FormatID: preSpec.FormatID,
			}, nil
		}
	}

	// Determine whether this extension is a container (PDF/OOXML) so we enforce the right raw cap
	// and never prefix-truncate container bytes.
	isContainer := false
	if ext != "" {
		if preSpec, ok := extToFormat[ext]; ok && preSpec.Container {
			isContainer = true
		}
	}

	maxRaw := req.MaxRawBytes
	maxText := req.MaxTextBytes
	if isContainer {
		maxRaw = clampCap(maxRaw, p.cfg.MaxContainerRawBytes, HardMaxRawBytes)
		maxText = clampCap(maxText, p.cfg.MaxContainerTextBytes, HardMaxTextBytes)
	} else {
		maxRaw = clampCap(maxRaw, p.cfg.MaxPlainRawBytes, HardMaxRawBytes)
		maxText = clampCap(maxText, p.cfg.MaxPlainTextBytes, HardMaxTextBytes)
	}

	// Open once via handle/FD-bound reader: checks offline/cloud placeholder, AllowedRoot scope,
	// size cap, computes SHA-256 fingerprint, and verifies pre/post handle identity & version.
	vr, openStatus, openReason, openErr := OpenAndReadVerified(ctx, req.NativePath, req.AllowedRoot, maxRaw, isContainer)
	if openStatus != StatusOK {
		res := &ExtractResult{
			Status: openStatus,
			Reason: openReason,
		}
		if vr != nil {
			res.TotalBytes = vr.TotalBytes
			res.Version = vr.Version
		}
		return res, openErr
	}

	// Resolve final format with leading bytes (magic-number & binary sniff).
	head := vr.Data
	if len(head) > BinarySniffWindowBytes {
		head = head[:BinarySniffWindowBytes]
	}
	spec, supported := LookupFormat(req.NativePath, head, req.AllowedGroups)
	if !supported {
		return &ExtractResult{
			Status:     StatusFormatUnsupported,
			Reason:     spec.Notes,
			FormatID:   spec.FormatID,
			TotalBytes: vr.TotalBytes,
			Version:    vr.Version,
		}, nil
	}

	// Enforce container magic-number validation (e.g. a renamed text file with .docx or .pdf ext).
	if spec.Container && !ValidateMagic(spec, head) {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           fmt.Sprintf("file magic bytes do not match registered format %s", spec.FormatID),
			FormatID:         spec.FormatID,
			ExtractorID:      spec.ExtractorID,
			ExtractorVersion: spec.ExtractorVersion,
			TotalBytes:       vr.TotalBytes,
			Version:          vr.Version,
		}, nil
	}

	var res *ExtractResult
	var err error
	if spec.Container {
		res, err = p.extractInWorker(ctx, spec, ext, req, vr, maxText)
	} else {
		switch spec.FormatID {
		case "html":
			res = ExtractHTMLBytes(ctx, vr.Data, vr.TotalBytes, vr.RawTruncated, req.Encoding, maxText)
		default:
			res = ExtractPlainTextBytes(ctx, vr.Data, vr.TotalBytes, vr.RawTruncated, req.Encoding, maxText)
		}
	}

	if res != nil {
		res.Version = vr.Version
		res.TotalBytes = vr.TotalBytes
		if res.IndexedBytes == 0 && res.IsUsableText() {
			res.IndexedBytes = int64(len(vr.Data))
		}
	}
	return res, err
}

func (p *Pool) extractInWorker(ctx context.Context, spec FormatSpec, ext string, req ExtractRequest, vr *VerifiedRead, maxText int64) (*ExtractResult, error) {
	softTimeout := req.SoftTimeout
	if softTimeout <= 0 {
		softTimeout = p.cfg.SoftTimeout
	}
	hardTimeout := req.HardTimeout
	if hardTimeout <= 0 {
		hardTimeout = p.cfg.HardTimeout
	}
	if hardTimeout < softTimeout {
		hardTimeout = softTimeout
	}

	// If no worker binary is configured/discovered:
	if p.cfg.WorkerBinary == "" {
		if !p.cfg.AllowInProcessFallback {
			return &ExtractResult{
				Status:           StatusError,
				Reason:           "isolated extractor worker binary (deziromenu-extractor) not configured or found",
				FormatID:         spec.FormatID,
				ExtractorID:      spec.ExtractorID,
				ExtractorVersion: spec.ExtractorVersion,
				TotalBytes:       vr.TotalBytes,
				Version:          vr.Version,
			}, errors.New("extractor worker binary not found")
		}
		ectx, cancel := context.WithTimeout(ctx, softTimeout)
		defer cancel()
		switch spec.FormatID {
		case "pdf":
			return ExtractPDFBytes(ectx, vr.Data, vr.TotalBytes, maxText), nil
		case "ooxml":
			return ExtractOOXMLBytes(ectx, ext, vr.Data, vr.TotalBytes, maxText, p.cfg.ContainerCaps), nil
		default:
			return &ExtractResult{Status: StatusFormatUnsupported, FormatID: spec.FormatID}, nil
		}
	}

	wp, err := p.borrowWorker()
	if err != nil {
		return &ExtractResult{
			Status:           StatusError,
			Reason:           "failed to start extractor worker: " + err.Error(),
			FormatID:         spec.FormatID,
			ExtractorID:      spec.ExtractorID,
			ExtractorVersion: spec.ExtractorVersion,
			TotalBytes:       vr.TotalBytes,
			Version:          vr.Version,
		}, err
	}

	reqID := fmt.Sprintf("w-%d", p.reqSeq.Add(1))
	wreq := WorkerRequest{
		V:             workerProtocolVersion,
		ID:            reqID,
		FormatID:      spec.FormatID,
		Extension:     ext,
		Encoding:      req.Encoding,
		TotalBytes:    vr.TotalBytes,
		RawTruncated:  vr.RawTruncated,
		MaxTextBytes:  maxText,
		Caps:          p.cfg.ContainerCaps,
		SoftTimeoutMS: int(softTimeout.Milliseconds()),
		PayloadLen:    int64(len(vr.Data)),
		TestHangMS:    req.TestHangMS,
	}

	type ioOutcome struct {
		resp WorkerResponse
		err  error
	}
	done := make(chan ioOutcome, 1)

	go func() {
		if werr := WriteWorkerRequest(wp.stdin, wreq, vr.Data); werr != nil {
			done <- ioOutcome{err: werr}
			return
		}
		resp, rerr := ReadWorkerResponse(wp.br)
		done <- ioOutcome{resp: resp, err: rerr}
	}()

	hardTimer := time.NewTimer(hardTimeout)
	defer hardTimer.Stop()

	select {
	case out := <-done:
		if out.err != nil {
			p.discardWorker(wp)
			if ctx.Err() != nil {
				st := StatusCancelled
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					st = StatusTimeout
				}
				return &ExtractResult{
					Status:           st,
					Reason:           ctx.Err().Error(),
					FormatID:         spec.FormatID,
					ExtractorID:      spec.ExtractorID,
					ExtractorVersion: spec.ExtractorVersion,
					TotalBytes:       vr.TotalBytes,
					Version:          vr.Version,
				}, ctx.Err()
			}
			return &ExtractResult{
				Status:           StatusError,
				Reason:           "extractor worker failed: " + out.err.Error(),
				FormatID:         spec.FormatID,
				ExtractorID:      spec.ExtractorID,
				ExtractorVersion: spec.ExtractorVersion,
				TotalBytes:       vr.TotalBytes,
				Version:          vr.Version,
			}, out.err
		}

		if out.resp.ID != reqID || out.resp.Status == StatusTimeout {
			// Discard worker if protocol desynced or hit soft timeout.
			p.discardWorker(wp)
		} else {
			p.returnWorker(wp)
		}

		return &ExtractResult{
			Text:             out.resp.Text,
			Status:           out.resp.Status,
			Reason:           out.resp.Reason,
			FormatID:         out.resp.FormatID,
			ExtractorID:      out.resp.ExtractorID,
			ExtractorVersion: out.resp.ExtractorVersion,
			EncodingUsed:     out.resp.EncodingUsed,
			Truncated:        out.resp.Truncated,
			IndexedBytes:     out.resp.IndexedBytes,
			TotalBytes:       vr.TotalBytes,
			Version:          vr.Version,
			HasVerifiedLines: out.resp.HasVerifiedLines,
			Sections:         out.resp.Sections,
		}, nil

	case <-ctx.Done():
		// Immediate hard kill on query cancellation or request deadline (Spec TXT-004, AC-TXT-08).
		p.discardWorker(wp)
		<-done // Reader goroutine unblocks immediately when stdout closes / process dies.
		st := StatusCancelled
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			st = StatusTimeout
		}
		return &ExtractResult{
			Status:           st,
			Reason:           "extraction terminated on context cancellation/deadline",
			FormatID:         spec.FormatID,
			ExtractorID:      spec.ExtractorID,
			ExtractorVersion: spec.ExtractorVersion,
			TotalBytes:       vr.TotalBytes,
			Version:          vr.Version,
		}, ctx.Err()

	case <-hardTimer.C:
		// Hard timeout (default 10s): force-kill unresponsive worker process (Spec TXT-003, AC-TXT-08).
		p.discardWorker(wp)
		<-done
		return &ExtractResult{
			Status:           StatusTimeout,
			Reason:           "extraction hard timeout exceeded; worker process terminated",
			FormatID:         spec.FormatID,
			ExtractorID:      spec.ExtractorID,
			ExtractorVersion: spec.ExtractorVersion,
			TotalBytes:       vr.TotalBytes,
			Version:          vr.Version,
		}, context.DeadlineExceeded
	}
}

func (p *Pool) borrowWorker() (*workerProc, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("extractor pool is closed")
	}
	for len(p.idleWorkers) > 0 {
		last := len(p.idleWorkers) - 1
		wp := p.idleWorkers[last]
		p.idleWorkers = p.idleWorkers[:last]
		if wp.isAlive() {
			p.mu.Unlock()
			return wp, nil
		}
		// Worker already exited (e.g. after 30s idle timeout); clean up tracking.
		delete(p.allWorkers, wp)
	}
	p.mu.Unlock()

	return p.spawnWorker()
}

func (p *Pool) spawnWorker() (*workerProc, error) {
	args := []string{
		"-idle-timeout", p.cfg.IdleTimeout.String(),
		"-max-payload", fmt.Sprintf("%d", p.cfg.MaxContainerRawBytes),
	}
	cmd := exec.Command(p.cfg.WorkerBinary, args...)
	configureWorkerCmd(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	// Discard stderr to prevent child from blocking on stderr pipe buffer.
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	wp := &workerProc{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		br:     bufio.NewReaderSize(stdout, 64<<10),
		exited: make(chan struct{}),
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		go func() {
			_ = cmd.Wait()
			close(wp.exited)
		}()
		wp.killAndWait()
		return nil, errors.New("extractor pool is closed")
	}
	p.allWorkers[wp] = struct{}{}
	p.mu.Unlock()

	// Dedicated reaper goroutine guarantees zero zombie processes and auto-prunes idle-exited workers.
	go func() {
		_ = cmd.Wait()
		close(wp.exited)
		p.mu.Lock()
		delete(p.allWorkers, wp)
		p.mu.Unlock()
	}()

	return wp, nil
}

func (p *Pool) returnWorker(wp *workerProc) {
	p.mu.Lock()
	if p.closed || !wp.isAlive() {
		delete(p.allWorkers, wp)
		p.mu.Unlock()
		wp.closeGracefulAndWait()
		return
	}
	p.idleWorkers = append(p.idleWorkers, wp)
	p.mu.Unlock()
}

func (p *Pool) discardWorker(wp *workerProc) {
	wp.killAndWait()
	p.mu.Lock()
	delete(p.allWorkers, wp)
	p.mu.Unlock()
}

func discoverWorkerBinary() string {
	binName := "deziromenu-extractor"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), binName)
		if info, serr := os.Stat(candidate); serr == nil && !info.IsDir() {
			return candidate
		}
	}
	if found, err := exec.LookPath(binName); err == nil {
		return found
	}
	return ""
}

// --- Priority Limiter (Interactive > Background) ---

type slotWaiter struct {
	granted chan struct{}
}

type priorityLimiter struct {
	mu          sync.Mutex
	maxSlots    int
	active      int
	closed      bool
	interactive []*slotWaiter
	background  []*slotWaiter
}

func newPriorityLimiter(maxSlots int) *priorityLimiter {
	if maxSlots < 1 {
		maxSlots = 1
	}
	return &priorityLimiter{maxSlots: maxSlots}
}

func (l *priorityLimiter) Active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

func (l *priorityLimiter) Acquire(ctx context.Context, pri Priority) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return errors.New("extractor pool closed")
	}
	if l.active < l.maxSlots && len(l.interactive) == 0 && (pri == PriorityInteractive || len(l.background) == 0) {
		l.active++
		l.mu.Unlock()
		return nil
	}
	w := &slotWaiter{granted: make(chan struct{})}
	if pri == PriorityInteractive {
		l.interactive = append(l.interactive, w)
	} else {
		l.background = append(l.background, w)
	}
	l.mu.Unlock()

	select {
	case <-w.granted:
		l.mu.Lock()
		closed := l.closed
		l.mu.Unlock()
		if closed {
			return errors.New("extractor pool closed")
		}
		if err := ctx.Err(); err != nil {
			l.Release()
			return err
		}
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		removed := l.removeWaiterLocked(w, pri)
		l.mu.Unlock()
		if !removed {
			// A Release() concurrently granted us a slot; return it cleanly.
			select {
			case <-w.granted:
				l.Release()
			default:
			}
		}
		return ctx.Err()
	}
}

func (l *priorityLimiter) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		if l.active > 0 {
			l.active--
		}
		return
	}
	// Interactive waiters always preempt background waiters.
	if len(l.interactive) > 0 {
		w := l.interactive[0]
		l.interactive = l.interactive[1:]
		close(w.granted)
		return
	}
	if len(l.background) > 0 {
		w := l.background[0]
		l.background = l.background[1:]
		close(w.granted)
		return
	}
	if l.active > 0 {
		l.active--
	}
}

func (l *priorityLimiter) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	for _, w := range l.interactive {
		close(w.granted)
	}
	for _, w := range l.background {
		close(w.granted)
	}
	l.interactive = nil
	l.background = nil
}

func (l *priorityLimiter) removeWaiterLocked(target *slotWaiter, pri Priority) bool {
	queue := &l.background
	if pri == PriorityInteractive {
		queue = &l.interactive
	}
	for i, w := range *queue {
		if w == target {
			*queue = append((*queue)[:i], (*queue)[i+1:]...)
			return true
		}
	}
	return false
}
