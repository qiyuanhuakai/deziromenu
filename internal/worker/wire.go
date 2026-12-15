// Package worker implements a single invocation on a pair of private pipes.
// Wire and menu API versions evolve independently from the index protocol.
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

const Version = 1
const MaxFrame = 1 << 20

type Job struct {
	Plugin   string            `json:"plugin,omitempty"`
	Revision string            `json:"revision,omitempty"`
	Handler  string            `json:"handler,omitempty"`
	Code     []byte            `json:"code,omitempty"`
	Modules  map[string][]byte `json:"-"`
	Args     map[string]any    `json:"args,omitempty"`
	Context  map[string]any    `json:"context,omitempty"`
	File     string            `json:"file,omitempty"`
	Folder   bool              `json:"folder,omitempty"`
}
type Call struct {
	Capability string `json:"capability"`
	Args       []any  `json:"args,omitempty"`
}
type Broker func(context.Context, Call) (any, error)

type Preview struct {
	Encoding       string `json:"encoding,omitempty"`
	OriginalWidth  int    `json:"original_width,omitempty"`
	OriginalHeight int    `json:"original_height,omitempty"`
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Size           int64  `json:"size"`
	Modified       int64  `json:"modified"`
	Revision       string `json:"source_revision"`
	Text           string `json:"text,omitempty"`
	Image          []byte `json:"image,omitempty"`
	Width          int    `json:"width,omitempty"`
	Height         int    `json:"height,omitempty"`
	Truncated      bool   `json:"truncated,omitempty"`
	Error          string `json:"error_code,omitempty"`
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
	if !utf8.Valid(p.r.Bytes()) || json.Unmarshal(p.r.Bytes(), &m) != nil || m.V != Version || m.ID == "" {
		return m, errors.New("INVALID_WORKER_FRAME")
	}
	return m, nil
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
