// Package worker implements a single invocation on a pair of private pipes.
// Wire and menu API versions evolve independently from the index protocol.
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	strict "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

const Version = 1
const MaxFrame = 1 << 20

type Job struct {
	ImageCopy *command.ImageCopy `json:"image_copy,omitempty"`
	Plugin    string             `json:"plugin,omitempty"`
	Revision  string             `json:"revision,omitempty"`
	Handler   string             `json:"handler,omitempty"`
	Code      []byte             `json:"code,omitempty"`
	Modules   map[string][]byte  `json:"-"`
	Args      map[string]any     `json:"args,omitempty"`
	Context   map[string]any     `json:"context,omitempty"`
	File      string             `json:"file,omitempty"`
	Folder    bool               `json:"folder,omitempty"`
}
type Call struct {
	Capability string `json:"capability"`
	Args       []any  `json:"args,omitempty"`
}
type Broker func(context.Context, Call) (any, error)

type PreviewFormula struct {
	TeX      string `json:"tex"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Baseline int    `json:"baseline"`
	Alpha    []byte `json:"alpha"`
}

type Preview struct {
	Rendered       string           `json:"rendered,omitempty"`
	Formulas       []PreviewFormula `json:"formulas,omitempty"`
	Encoding       string           `json:"encoding,omitempty"`
	OriginalWidth  int              `json:"original_width,omitempty"`
	OriginalHeight int              `json:"original_height,omitempty"`
	Kind           string           `json:"kind"`
	Name           string           `json:"name"`
	Size           int64            `json:"size"`
	Modified       int64            `json:"modified"`
	Revision       string           `json:"source_revision"`
	Text           string           `json:"text,omitempty"`
	Image          []byte           `json:"image,omitempty"`
	Width          int              `json:"width,omitempty"`
	Height         int              `json:"height,omitempty"`
	Truncated      bool             `json:"truncated,omitempty"`
	Error          string           `json:"error_code,omitempty"`
}
type Result struct {
	Outcome command.Outcome `json:"outcome"`
	Preview *Preview        `json:"preview,omitempty"`
}
type message struct {
	V      int     `json:"v"`
	ID     string  `json:"id"`
	Method string  `json:"method"`
	Seq    int     `json:"seq,omitempty"`
	Job    *Job    `json:"params,omitempty"`
	Call   *Call   `json:"host_call,omitempty"`
	Result *Result `json:"result,omitempty"`
	Value  any     `json:"value,omitempty"`
	Error  string  `json:"error,omitempty"`
}
type pipe struct {
	mu sync.Mutex
	r  *bufio.Scanner
	w  io.Writer
}

func channel(r io.Reader, w io.Writer) *pipe {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), MaxFrame)
	return &pipe{r: s, w: w}
}
func (p *pipe) send(m message) error {
	m.V = Version
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) >= MaxFrame {
		return command.ErrLimit
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err = p.w.Write(append(b, '\n'))
	return err
}
func (p *pipe) recv() (message, error) {
	var m message
	if !p.r.Scan() {
		if err := p.r.Err(); err != nil {
			return m, err
		}
		return m, io.EOF
	}
	// Reject duplicates, unknown members, invalid UTF-8 and mixed
	// message types before a request can reach the host broker.
	if strict.Unmarshal(p.r.Bytes(), &m, strict.RejectUnknownMembers(true)) != nil || !m.valid() {
		return m, errors.New("INVALID_WORKER_FRAME")
	}
	return m, nil
}

func (m message) valid() bool {
	if m.V != Version || m.ID == "" || len(m.ID) > 128 || len(m.Error) > 4096 {
		return false
	}
	switch m.Method {
	case "hello", "cancel", "close":
		return m.Seq == 0 && m.Job == nil && m.Call == nil && m.Result == nil && m.Value == nil && m.Error == ""
	case "host_call":
		return m.Seq > 0 && m.Job == nil && m.Call != nil && m.Call.Capability != "" && m.Result == nil && m.Value == nil && m.Error == ""
	case "host_result":
		return m.Seq > 0 && m.Job == nil && m.Call == nil && m.Result == nil && (m.Value == nil || m.Error == "")
	case "result":
		return m.Seq == 0 && m.Job == nil && m.Call == nil && m.Value == nil && (m.Result != nil) != (m.Error != "")
	case "module", "execute", "query", "validate", "invoke_action", "preview_plugin", "preview", ImageCopyMethod, GitVersionMethod:
		return m.Seq == 0 && m.Job != nil && m.Call == nil && m.Result == nil && m.Value == nil && m.Error == ""
	default:
		return false
	}
}

type Run func(context.Context, string, Job, Broker) (Result, error)

// Serve consumes one invocation. Only the parent may initiate a job. A
// separate reader interrupts a running interpreter even during a host call.
func Serve(in io.Reader, out io.Writer, run Run) error {
	p := channel(in, out)
	hello, err := p.recv()
	if err != nil || hello.Method != "hello" {
		return errors.New("INVALID_HANDSHAKE")
	}
	id := hello.ID
	if err = p.send(message{ID: id, Method: "hello"}); err != nil {
		return err
	}
	modules := map[string][]byte{}
	total := 0
	var m message
	for {
		m, err = p.recv()
		if err != nil {
			return err
		}
		if m.ID != id || m.Job == nil {
			return command.ErrInvalid
		}
		if m.Method != "module" {
			break
		}
		total += len(m.Job.Code)
		if total > 2<<20 || len(m.Job.Code) > 256<<10 || len(modules) >= 64 || modules[m.Job.File] != nil {
			return command.ErrLimit
		}
		modules[m.Job.File] = m.Job.Code
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replies := make(chan message)
	go func() {
		defer cancel()
		for {
			r, err := p.recv()
			if err != nil || r.ID != id || r.Method != "host_result" {
				return
			} // cancel, close or parent death
			select {
			case replies <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	seq := 0
	broker := func(ctx context.Context, c Call) (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		seq++
		if seq > 64 {
			return nil, command.ErrLimit
		}
		if err := p.send(message{ID: id, Method: "host_call", Seq: seq, Call: &c}); err != nil {
			return nil, err
		}
		select {
		case r := <-replies:
			if r.Seq != seq {
				return nil, command.ErrStale
			}
			if r.Error != "" {
				return nil, errors.New(r.Error)
			}
			return r.Value, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.Job.Modules = modules
	result, err := run(ctx, m.Method, *m.Job, broker)
	reply := message{ID: id, Method: "result", Result: &result}
	if err != nil {
		reply.Result = nil
		reply.Error = fmt.Sprintf("%.1024s", err.Error())
	}
	if err = p.send(reply); errors.Is(err, command.ErrLimit) {
		return p.send(message{ID: id, Method: "result", Error: command.ErrLimit.Error()})
	}
	return err
}
