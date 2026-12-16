// Package menuapi connects local, same-owner clients to the GUI's menu service.
// Each connection carries one framed request. Disconnect cancels the operation.
// Index IPC stays on its own endpoint and never receives menu messages.
package menuapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

const Prefix = "menu.v1."

var ErrUnavailable = errors.New("MENU_UNAVAILABLE")

type Request struct {
	Policy  string          `json:"policy_revision,omitempty"`
	Method  string          `json:"-"`
	Caller  string          `json:"caller"`
	Query   string          `json:"query,omitempty"`
	Sort    model.SortOrder `json:"sort,omitempty"`
	Offset  int             `json:"offset,omitempty"`
	Limit   int             `json:"limit,omitempty"`
	Command command.Request `json:"command,omitempty"`
}
type App struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Plugin is deliberately separate from the private installation record.
type Plugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Dev     bool   `json:"development,omitempty"`
}

// MCPMetadata intentionally has no path, template, defaults, search terms,
// caller-supplied subtitle or action target. Library entries only set ID and title.
type MCPMetadata struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Available *bool         `json:"available,omitempty"`
	Kind      string        `json:"kind,omitempty"`
	Args      []command.Arg `json:"args,omitempty"`
}
type MCPExecution struct {
	Status    string `json:"status"`
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}
type Response struct {
	Entries   []MCPMetadata        `json:"entries,omitempty"`
	Execution *MCPExecution        `json:"execution,omitempty"`
	Plugins   []Plugin             `json:"plugins,omitempty"`
	Commands  []command.Descriptor `json:"commands,omitempty"`
	Apps      []App                `json:"apps,omitempty"`
	Outcome   *command.Outcome     `json:"outcome,omitempty"`
	Next      int                  `json:"next,omitempty"`
}
type Handler func(context.Context, Request) (Response, error)

func Address(p persistence.Paths) string {
	if runtime.GOOS == "windows" {
		key := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(p.ConfigDir))))
		return fmt.Sprintf(`\\.\pipe\DeziroMenu-menu-v1-%x`, key[:10])
	}
	return filepath.Join(p.RuntimeDir, "menu.sock")
}
func Code(err error) string {
	var app *model.AppError
	if errors.As(err, &app) {
		return string(app.Code)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "CANCELLED"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, protocol.ErrFrameTooLarge):
		return "BUDGET_EXCEEDED"
	}
	for _, v := range []error{ErrUnavailable, command.ErrDenied, command.ErrUnsupported, command.ErrInvalid, command.ErrLimit, command.ErrStale, command.ErrInteractive} {
		if errors.Is(err, v) {
			return v.Error()
		}
	}
	if err != nil {
		switch err.Error() {
		case "PLUGIN_DISABLED", "PLUGIN_API_MISMATCH", "PERMISSION_REQUIRED", "INVALID_MANIFEST", "INVALID_PACKAGE", "WORKER_UNAVAILABLE", "LUA_SYNTAX", "BUDGET_EXCEEDED", "LUA_RUNTIME", "TARGET_CHANGED", "UNSUPPORTED", "LUA_HANDLER_MISSING":
			return err.Error()
		}
	}
	return "MENU_ERROR"
}

type Server struct {
	listener platform.IPCListener
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func Listen(parent context.Context, p persistence.Paths, h Handler) (*Server, error) {
	l, err := platform.ListenIPC(Address(p))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Server{listener: l, cancel: cancel}
	context.AfterFunc(ctx, func() { _ = l.Close() })
	slots := make(chan struct{}, 8)
	s.wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if v, ok := c.(platform.IPCConn); !ok || !v.PeerVerified() {
				c.Close()
				continue
			}
			select {
			case slots <- struct{}{}:
				s.wg.Go(func() { defer func() { <-slots }(); serve(ctx, c, h) })
			default:
				c.Close()
			}
		}
	})
	return s, nil
}
func (s *Server) Close() {
	if s != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func serve(parent context.Context, c net.Conn, h Handler) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
	fr := protocol.NewFrameReader(c)
	f, err := fr.ReadFrame()
	if err != nil || f.Kind() != protocol.FrameRequest || len(f.ID) > 128 {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	// No subscription or heartbeat. A second frame or EOF terminates this call.
	go func() { _, _ = fr.ReadFrame(); cancel() }()
	q := Request{}
	q.Method = strings.TrimPrefix(f.Method, Prefix)
	var resp Response
	if q.Method == f.Method || f.UnmarshalParams(&q) != nil || (q.Caller != command.CLI && q.Caller != command.MCP) || q.Offset < 0 || q.Limit < 0 || q.Limit > 200 || !command.ValidText(q.Query, 16384) {
		err = command.ErrInvalid
	} else {
		if q.Limit == 0 {
			q.Limit = 50
		}
		q.Command.Caller = q.Caller
		resp, err = h(ctx, q)
	}
	if errors.Is(err, command.ErrInteractive) {
		err = nil
		resp = Response{Outcome: &command.Outcome{Type: "requires_interaction"}}
	}
	var out protocol.Frame
	if err == nil {
		out, err = protocol.NewResponse(f.ID, resp)
	}
	if err != nil {
		out = errorFrame(f.ID, err)
	}
	if err = protocol.WriteFrame(c, out); errors.Is(err, protocol.ErrFrameTooLarge) {
		_ = protocol.WriteFrame(c, errorFrame(f.ID, err))
	}
}
func errorFrame(id string, err error) protocol.Frame {
	code := Code(err)
	return protocol.NewErrorResponse(id, model.NewError(model.ErrorCode(code), code))
}

func Call(ctx context.Context, p persistence.Paths, q Request) (Response, error) {
	var resp Response
	if ctx.Err() != nil {
		return resp, ctx.Err()
	}
	c, err := platform.DialIPC(ctx, Address(p))
	if err != nil {
		if ctx.Err() != nil {
			return resp, ctx.Err()
		}
		return resp, ErrUnavailable
	}
	defer c.Close()
	if !c.PeerVerified() || !ownedServer(c) {
		return resp, command.ErrDenied
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
	}
	f, err := protocol.NewRequest("m1", Prefix+q.Method, q)
	if err != nil {
		return resp, err
	}
	if err = protocol.WriteFrame(c, f); err != nil {
		return resp, err
	}
	out, err := protocol.NewFrameReader(c).ReadFrame()
	if ctx.Err() != nil {
		return resp, ctx.Err()
	}
	if err != nil {
		return resp, err
	}
	if out.ID != f.ID || out.Kind() != protocol.FrameResponse {
		return resp, command.ErrInvalid
	}
	if out.Error != nil {
		return resp, out.Error
	}
	err = out.UnmarshalResult(&resp)
	return resp, err
}
