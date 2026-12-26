package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

const (
	GitVersionMethod = "git_version"
	LuaBudgetBytes   = 16 << 20
	LuaInstructions  = 500_000
	MaxQueue         = 8
	QueryDeadline    = time.Second
	ActionDeadline   = 5 * time.Second
	ToolDeadline     = 3 * time.Second
)

type Stats struct {
	Admitted      int    `json:"admitted"`
	PluginPreview bool   `json:"plugin_preview"`
	ToolPID       int    `json:"tool_pid"`
	LuaPID        int    `json:"lua_pid"`
	PreviewPID    int    `json:"preview_pid"`
	Cancelled     int    `json:"cancelled"`
	Timeouts      int    `json:"timeouts"`
	LastError     string `json:"last_error"`
}
type Supervisor struct {
	Path      string
	mu        sync.Mutex
	stats     Stats
	slots     [3]chan struct{}
	queue     chan struct{}
	callbacks chan struct{}
	wg        sync.WaitGroup
	ctx       context.Context
	stop      context.CancelFunc
}

func New(path string) *Supervisor {
	if path == "" {
		if exe, err := os.Executable(); err == nil {
			path = filepath.Join(filepath.Dir(exe), "deziromenu-worker")
			if runtime.GOOS == "windows" {
				path += ".exe"
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Supervisor{Path: path, slots: [3]chan struct{}{make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)}, queue: make(chan struct{}, MaxQueue), callbacks: make(chan struct{}, 2), ctx: ctx, stop: cancel}
}
func (s *Supervisor) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.stats
	result.Admitted = len(s.queue)
	return result
}
func (s *Supervisor) Close() {
	s.mu.Lock()
	s.stop()
	s.mu.Unlock()
	s.wg.Wait()
}
func (s *Supervisor) Run(parent context.Context, method string, j Job, broker Broker) (out Result, err error) {
	if !filepath.IsAbs(s.Path) {
		return out, errors.New("WORKER_UNAVAILABLE")
	}
	if err = parent.Err(); err != nil {
		return
	}
	mode, idx, timeout := "lua", 0, ActionDeadline
	switch method {
	case GitVersionMethod:
		mode, idx, timeout = GitVersionMethod, 2, ToolDeadline
	case "query":
		timeout = QueryDeadline
	case "preview", ImageCopyMethod:
		mode = "preview"
		idx = 1
	case "execute", "invoke_action", "validate", "preview_plugin":
	default:
		return out, command.ErrUnsupported
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return out, context.Canceled
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	off := context.AfterFunc(s.ctx, cancel)
	defer off()
	select {
	case s.queue <- struct{}{}:
		defer func() { <-s.queue }()
	default:
		return out, command.ErrLimit
	}
	select {
	case s.slots[idx] <- struct{}{}:
		defer func() { <-s.slots[idx] }()
	case <-ctx.Done():
		return out, ctx.Err()
	}
	if err = ctx.Err(); err != nil {
		return
	}
	cmd := exec.Command(s.Path, mode)
	// The worker receives no user tokens, home, search path or inherited handles.
	cmd.Env = []string{"GOMEMLIMIT=128MiB", "GOMAXPROCS=2"}
	cmd.Dir = filepath.Dir(s.Path)
	configure(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return out, err
	}
	defer in.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return out, err
	}
	defer stdout.Close()
	if err = cmd.Start(); err != nil {
		return out, err
	}
	terminate, closeJob, err := contain(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return out, err
	}
	defer closeJob()
	pid := cmd.Process.Pid
	s.mu.Lock()
	if idx == 2 {
		s.stats.ToolPID = pid
	} else if idx == 0 {
		s.stats.LuaPID = pid
		s.stats.PluginPreview = method == "preview_plugin"
	} else {
		s.stats.PreviewPID = pid
	}
	s.mu.Unlock()
	p := channel(stdout, in)
	id := uuid.NewString()
	exited := make(chan struct{})
	watch := make(chan struct{})
	go func() {
		defer close(watch)
		select {
		case <-exited:
			return
		case <-ctx.Done():
		}
		// A wedged decoder may never read another byte. Do not block the kill path.
		go func() { _ = p.send(message{ID: id, Method: "cancel"}) }()
		select {
		case <-exited:
		case <-time.After(250 * time.Millisecond):
			terminate()
		}
	}()
	defer func() {
		_ = in.Close()
		if err != nil && ctx.Err() == nil {
			terminate()
		}
		waitErr := cmd.Wait()
		close(exited)
		<-watch
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err == nil && waitErr != nil {
			err = errors.New("WORKER_EXIT")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if idx == 2 {
			s.stats.ToolPID = 0
		} else if idx == 0 {
			s.stats.LuaPID = 0
			s.stats.PluginPreview = false
		} else {
			s.stats.PreviewPID = 0
		}
		if err != nil {
			out = Result{}
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				s.stats.Timeouts++
				s.stats.LastError = "TIMEOUT"
			case errors.Is(err, context.Canceled):
				s.stats.Cancelled++
				s.stats.LastError = "CANCELLED"
			default:
				s.stats.LastError = "WORKER_ERROR"
				for _, code := range []string{"BUDGET_EXCEEDED", "TARGET_CHANGED", "PERMISSION_REQUIRED", "UNSUPPORTED", "INVALID_ARGUMENT", "LUA_SYNTAX", "LUA_ERROR", "LUA_HANDLER_MISSING", "LUA_RUNTIME", "WORKER_EXIT", "TOOL_UNAVAILABLE", "WORKER_HANDSHAKE", "INDEX_UNAVAILABLE"} {
					if err.Error() == code || strings.HasPrefix(err.Error(), code+":") {
						s.stats.LastError = code
						break
					}
				}
			}
		}
	}()
	if err = p.send(message{ID: id, Method: "hello"}); err != nil {
		return out, err
	}
	h, err := p.recv()
	if err != nil || h.ID != id || h.Method != "hello" {
		return out, errors.New("WORKER_HANDSHAKE")
	}
	for path, src := range j.Modules {
		if err = p.send(message{ID: id, Method: "module", Job: &Job{File: path, Code: src}}); err != nil {
			return out, err
		}
	}
	if err = p.send(message{ID: id, Method: method, Job: &j}); err != nil {
		return out, err
	}
	for seq := 1; seq <= 65; seq++ {
		m, e := p.recv()
		if e != nil {
			return out, fmt.Errorf("WORKER_PROTOCOL: %w", e)
		}
		if m.ID != id {
			return out, command.ErrStale
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if m.Method == "result" {
			if m.Error != "" {
				return out, errors.New(m.Error)
			}
			// Session IDs belong to the host. A Lua result cannot inject a
			// session or smuggle a second, unvalidated preview payload.
			if m.Result == nil || m.Result.Outcome.Session != "" || (m.Result.Preview != nil) != (method == "preview") {
				return out, command.ErrInvalid
			}
			if method == "preview" {
				if e = m.Result.Preview.Validate(j); e != nil {
					return out, e
				}
			} else {
				if e = m.Result.Outcome.Validate(); e != nil {
					return out, e
				}
			}
			_ = p.send(message{ID: id, Method: "close"})
			return *m.Result, nil
		}
		if m.Method != "host_call" || m.Seq != seq || m.Call == nil || seq > 64 {
			return out, command.ErrInvalid
		}
		reply := message{ID: id, Method: "host_result", Seq: seq}
		e = command.ErrDenied
		if broker != nil {
			reply.Value, e = s.boundedCall(ctx, broker, *m.Call)
		}
		if e != nil {
			reply.Value = nil
			reply.Error = e.Error()
		}
		if err = p.send(reply); err != nil {
			return out, err
		}
	}
	return out, command.ErrLimit
}

// An uninterruptible OS call must not block cancellation of a worker or
// create an unbounded number of orphaned goroutines. The broker also checks
// the invocation context before committing any externally visible operation.
func (s *Supervisor) boundedCall(ctx context.Context, broker Broker, call Call) (any, error) {
	select {
	case s.callbacks <- struct{}{}:
	default:
		return nil, command.ErrLimit
	}
	type answer struct {
		v any
		e error
	}
	ch := make(chan answer, 1)
	go func() {
		defer func() { <-s.callbacks }()
		if ctx.Err() != nil {
			return
		}
		v, e := broker(ctx, call)
		ch <- answer{v, e}
	}()
	select {
	case a := <-ch:
		return a.v, a.e
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
