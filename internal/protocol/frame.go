package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Protocol constants per Spec §13.1.
const (
	Version           = model.ProtocolVersion // 1
	MaxFrameBytes     = 1 << 20               // 1 MiB strict per-frame cap
	DefaultBatchLimit = 50
	MaxBatchLimit     = 200
)

// RPC method names per Spec §13.1.
const (
	MethodHello              = "hello"
	MethodSearch             = "search"
	MethodCancel             = "cancel"
	MethodSourcesList        = "sources.list"
	MethodSourcesAdd         = "sources.add"
	MethodSourcesUpdate      = "sources.update"
	MethodSourcesRemove      = "sources.remove"
	MethodIndexStatus        = "index.status"
	MethodIndexPause         = "index.pause"
	MethodIndexResume        = "index.resume"
	MethodIndexRebuild       = "index.rebuild"
	MethodContentConfigure   = "content.configure"
	MethodContentClear       = "content.clear"
	MethodDiagnosticsSummary = "diagnostics.summary"
	MethodMemoryTrim         = "memory.trim"
	MethodDaemonStop         = "daemon.stop"
	MethodSubscribe          = "subscribe"
	MethodUnsubscribe        = "unsubscribe"
)

// Subscription event names.
const (
	EventIndexStatus    = "index.status"
	EventSourceChanged  = "source.changed"
	EventJobProgress    = "job.progress"
	EventDaemonStopping = "daemon.stopping"
)

// FrameKind classifies an IPC envelope.
type FrameKind string

const (
	FrameRequest  FrameKind = "request"
	FrameResponse FrameKind = "response"
	FrameEvent    FrameKind = "event"
)

// ErrFrameTooLarge is returned when an incoming or outgoing JSONL frame exceeds MaxFrameBytes.
var ErrFrameTooLarge = errors.New("protocol: frame exceeds 1 MiB limit")

// ErrInvalidUTF8 is returned when a frame contains invalid UTF-8 bytes.
var ErrInvalidUTF8 = errors.New("protocol: frame is not valid UTF-8")

// Frame is the multiplexed JSONL wire envelope per Spec §13.1.
// Request frames populate V, ID, Method, Params.
// Response frames populate V, ID, Result or Error.
// Event frames populate V, Event, Seq, Payload.
type Frame struct {
	V       int             `json:"v"`
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *model.AppError `json:"error,omitempty"`
	Event   string          `json:"event,omitempty"`
	Seq     uint64          `json:"seq,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Kind determines whether f is a request, response, or event frame.
func (f Frame) Kind() FrameKind {
	if f.Method != "" {
		return FrameRequest
	}
	if f.Event != "" {
		return FrameEvent
	}
	return FrameResponse
}

// Validate checks protocol version and structural envelope validity.
func (f Frame) Validate() error {
	if f.V != Version {
		return model.NewError(model.ErrProtocolMismatch, fmt.Sprintf("unsupported protocol version %d (expected %d)", f.V, Version))
	}
	hasMethod := f.Method != ""
	hasEvent := f.Event != ""
	hasResp := len(f.Result) > 0 || f.Error != nil
	if hasMethod && hasEvent {
		return model.NewError(model.ErrInvalidQuery, "frame cannot set both method and event")
	}
	if hasMethod && hasResp {
		return model.NewError(model.ErrInvalidQuery, "request frame cannot set result or error")
	}
	if hasEvent && hasResp {
		return model.NewError(model.ErrInvalidQuery, "event frame cannot set result or error")
	}
	if hasMethod && f.ID == "" {
		return model.NewError(model.ErrInvalidQuery, "request frame requires non-empty id")
	}
	if !hasMethod && !hasEvent && f.ID == "" {
		return model.NewError(model.ErrInvalidQuery, "response frame requires non-empty id")
	}
	return nil
}

// NewRequest constructs a versioned request Frame.
func NewRequest(id, method string, params any) (Frame, error) {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal params for %s: %w", method, err)
		}
		raw = b
	}
	return Frame{
		V:      Version,
		ID:     id,
		Method: method,
		Params: raw,
	}, nil
}

// NewResponse constructs a versioned success response Frame.
func NewResponse(id string, result any) (Frame, error) {
	var raw json.RawMessage
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal result for %s: %w", id, err)
		}
		raw = b
	} else {
		raw = json.RawMessage(`{}`)
	}
	return Frame{
		V:      Version,
		ID:     id,
		Result: raw,
	}, nil
}

// NewErrorResponse constructs a versioned error response Frame.
func NewErrorResponse(id string, err *model.AppError) Frame {
	if err == nil {
		err = model.NewError(model.ErrInternal, "unknown error")
	}
	return Frame{
		V:     Version,
		ID:    id,
		Error: err,
	}
}

// NewEvent constructs a versioned event Frame with a monotonic sequence number.
func NewEvent(event string, seq uint64, payload any) (Frame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Frame{}, fmt.Errorf("marshal event %s: %w", event, err)
		}
		raw = b
	}
	return Frame{
		V:       Version,
		Event:   event,
		Seq:     seq,
		Payload: raw,
	}, nil
}

// EncodeFrame serializes a Frame as a single newline-terminated UTF-8 JSONL line, enforcing MaxFrameBytes.
func EncodeFrame(f Frame) ([]byte, error) {
	if f.V == 0 {
		f.V = Version
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	if len(b)+1 > MaxFrameBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, len(b)+1)
	}
	if !utf8.Valid(b) {
		return nil, ErrInvalidUTF8
	}
	b = append(b, '\n')
	return b, nil
}

// DecodeFrame parses a single JSONL line (with or without trailing \n/\r\n), enforcing MaxFrameBytes and UTF-8.
func DecodeFrame(line []byte) (Frame, error) {
	if len(line) > MaxFrameBytes {
		return Frame{}, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, len(line))
	}
	trimmed := bytes.TrimRight(line, "\r\n")
	if !utf8.Valid(trimmed) {
		return Frame{}, ErrInvalidUTF8
	}
	var f Frame
	if err := json.Unmarshal(trimmed, &f); err != nil {
		return Frame{}, fmt.Errorf("protocol: invalid JSON frame: %w", err)
	}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// FrameReader reads bounded JSONL frames from an io.Reader without allocating past MaxFrameBytes.
type FrameReader struct {
	r        *bufio.Reader
	maxBytes int
}

// NewFrameReader creates a bounded JSONL FrameReader (defaulting to MaxFrameBytes).
func NewFrameReader(r io.Reader) *FrameReader {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 64*1024)
	}
	return &FrameReader{
		r:        br,
		maxBytes: MaxFrameBytes,
	}
}

// ReadFrame reads the next non-empty JSONL line up to maxBytes and decodes it.
func (fr *FrameReader) ReadFrame() (Frame, error) {
	for {
		var buf []byte
		for {
			part, isPrefix, err := fr.r.ReadLine()
			if err != nil {
				if len(buf) == 0 {
					return Frame{}, err
				}
				if errors.Is(err, io.EOF) {
					buf = append(buf, part...)
					break
				}
				return Frame{}, err
			}
			if len(buf)+len(part) > fr.maxBytes {
				// Drain remainder of oversized line so stream stays framed or caller closes.
				for isPrefix {
					_, isPrefix, err = fr.r.ReadLine()
					if err != nil {
						break
					}
				}
				return Frame{}, ErrFrameTooLarge
			}
			buf = append(buf, part...)
			if !isPrefix {
				break
			}
		}
		trimmed := bytes.TrimSpace(buf)
		if len(trimmed) == 0 {
			continue
		}
		return DecodeFrame(trimmed)
	}
}

// WriteFrame encodes and writes a single JSONL frame to w.
func WriteFrame(w io.Writer, f Frame) error {
	b, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// UnmarshalParams decodes f.Params into dst.
func (f Frame) UnmarshalParams(dst any) error {
	if len(f.Params) == 0 {
		return nil
	}
	return json.Unmarshal(f.Params, dst)
}

// UnmarshalResult decodes f.Result into dst.
func (f Frame) UnmarshalResult(dst any) error {
	if f.Error != nil {
		return f.Error
	}
	if len(f.Result) == 0 {
		return nil
	}
	return json.Unmarshal(f.Result, dst)
}

// UnmarshalPayload decodes f.Payload into dst.
func (f Frame) UnmarshalPayload(dst any) error {
	if len(f.Payload) == 0 {
		return nil
	}
	return json.Unmarshal(f.Payload, dst)
}
