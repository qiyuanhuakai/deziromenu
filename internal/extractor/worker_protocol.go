package extractor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	workerMaxHeaderLineBytes   = 64 << 10       // 64 KiB max request header JSON line
	workerMaxResponseLineBytes = 20 << 20       // 20 MiB max response JSON line (covers 8 MiB UTF-8 text + escaping + metadata)
	workerProtocolVersion      = 1
)

// WorkerRequest is the bounded JSON header written on stdin to deziromenu-extractor,
// immediately followed by PayloadLen raw source bytes (read from a verified handle in the host).
type WorkerRequest struct {
	V             int           `json:"v"`
	ID            string        `json:"id"`
	FormatID      string        `json:"format_id"`
	Extension     string        `json:"extension"`
	Encoding      string        `json:"encoding,omitempty"`
	TotalBytes    int64         `json:"total_bytes"`
	RawTruncated  bool          `json:"raw_truncated,omitempty"`
	MaxTextBytes  int64         `json:"max_text_bytes"`
	Caps          ContainerCaps `json:"caps"`
	SoftTimeoutMS int           `json:"soft_timeout_ms"`
	PayloadLen    int64         `json:"payload_len"`
	TestHangMS    int           `json:"test_hang_ms,omitempty"`
}

// WorkerResponse is the bounded JSONL response written on stdout by deziromenu-extractor.
type WorkerResponse struct {
	V                int           `json:"v"`
	ID               string        `json:"id"`
	Status           Status        `json:"status"`
	Reason           string        `json:"reason,omitempty"`
	Text             string        `json:"text,omitempty"`
	FormatID         string        `json:"format_id,omitempty"`
	ExtractorID      string        `json:"extractor_id,omitempty"`
	ExtractorVersion string        `json:"extractor_version,omitempty"`
	EncodingUsed     string        `json:"encoding_used,omitempty"`
	Truncated        bool          `json:"truncated,omitempty"`
	IndexedBytes     int64         `json:"indexed_bytes"`
	TotalBytes       int64         `json:"total_bytes"`
	HasVerifiedLines bool          `json:"has_verified_lines,omitempty"`
	Sections         []SectionSpan `json:"sections,omitempty"`
}

// WriteWorkerRequest frames a WorkerRequest header JSON line followed by exact payload bytes.
func WriteWorkerRequest(w io.Writer, req WorkerRequest, payload []byte) error {
	req.V = workerProtocolVersion
	req.PayloadLen = int64(len(payload))
	hdr, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal worker request: %w", err)
	}
	if len(hdr)+1 > workerMaxHeaderLineBytes {
		return fmt.Errorf("worker request header exceeds %d bytes", workerMaxHeaderLineBytes)
	}
	hdr = append(hdr, '\n')
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadWorkerRequest reads one framed WorkerRequest and its bounded payload bytes.
func ReadWorkerRequest(br *bufio.Reader, maxPayload int64) (WorkerRequest, []byte, error) {
	if maxPayload <= 0 {
		maxPayload = DefaultMaxContainerRawBytes
	}
	if maxPayload > HardMaxRawBytes {
		maxPayload = HardMaxRawBytes
	}

	line, err := readBoundedLine(br, workerMaxHeaderLineBytes)
	if err != nil {
		return WorkerRequest{}, nil, err
	}

	var req WorkerRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return WorkerRequest{}, nil, fmt.Errorf("invalid worker request header: %w", err)
	}
	if req.V != workerProtocolVersion {
		return WorkerRequest{}, nil, fmt.Errorf("unsupported worker protocol version %d", req.V)
	}
	if req.PayloadLen < 0 || req.PayloadLen > maxPayload {
		return WorkerRequest{}, nil, fmt.Errorf("worker payload_len %d out of bounds [0, %d]", req.PayloadLen, maxPayload)
	}

	payload := make([]byte, req.PayloadLen)
	if req.PayloadLen > 0 {
		if _, err := io.ReadFull(br, payload); err != nil {
			return WorkerRequest{}, nil, fmt.Errorf("read worker payload: %w", err)
		}
	}
	return req, payload, nil
}

// WriteWorkerResponse writes a single newline-delimited WorkerResponse JSON line.
func WriteWorkerResponse(w io.Writer, resp WorkerResponse) error {
	resp.V = workerProtocolVersion
	data, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal worker response: %w", err)
	}
	if len(data)+1 > workerMaxResponseLineBytes {
		return fmt.Errorf("worker response exceeds %d bytes", workerMaxResponseLineBytes)
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

// ReadWorkerResponse reads a single bounded WorkerResponse JSON line.
func ReadWorkerResponse(br *bufio.Reader) (WorkerResponse, error) {
	line, err := readBoundedLine(br, workerMaxResponseLineBytes)
	if err != nil {
		return WorkerResponse{}, err
	}
	var resp WorkerResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return WorkerResponse{}, fmt.Errorf("invalid worker response: %w", err)
	}
	if resp.V != workerProtocolVersion {
		return WorkerResponse{}, fmt.Errorf("unsupported worker response protocol version %d", resp.V)
	}
	return resp, nil
}

func readBoundedLine(br *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf)+len(chunk) > maxBytes {
			return nil, fmt.Errorf("frame line exceeds limit %d bytes", maxBytes)
		}
		buf = append(buf, chunk...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) == 0 {
			return nil, io.EOF
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, err
	}
	line := strings.TrimSpace(string(buf))
	if line == "" {
		return nil, io.EOF
	}
	return []byte(line), nil
}

// RunWorkerLoop runs the isolated worker stdio loop (used by cmd/deziromenu-extractor).
// It exits cleanly with nil after idleTimeout of inactivity or when stdin reaches EOF (parent exit).
func RunWorkerLoop(ctx context.Context, r io.Reader, w io.Writer, idleTimeout time.Duration, maxPayload int64) error {
	if idleTimeout <= 0 {
		idleTimeout = DefaultWorkerIdleTimeout
	}
	if maxPayload <= 0 {
		maxPayload = HardMaxRawBytes
	}

	type readItem struct {
		req     WorkerRequest
		payload []byte
		err     error
	}

	br := bufio.NewReaderSize(r, 64<<10)
	reqCh := make(chan readItem, 1)
	nextCh := make(chan struct{}, 1)

	go func() {
		defer close(reqCh)
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-nextCh:
				if !ok {
					return
				}
			}
			req, payload, err := ReadWorkerRequest(br, maxPayload)
			select {
			case reqCh <- readItem{req: req, payload: payload, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	timer := time.NewTimer(idleTimeout)
	defer timer.Stop()

	for {
		// Signal reader goroutine to fetch next request.
		select {
		case nextCh <- struct{}{}:
		case <-ctx.Done():
			return nil
		}

		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(idleTimeout)

		var item readItem
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			// Idle timeout reached: exit cleanly per Spec §15.2 (30s default).
			return nil
		case got, ok := <-reqCh:
			if !ok {
				return nil
			}
			item = got
		}

		if item.err != nil {
			if errors.Is(item.err, io.EOF) {
				return nil
			}
			return item.err
		}

		resp := executeWorkerRequest(ctx, item.req, item.payload)
		if err := WriteWorkerResponse(w, resp); err != nil {
			return err
		}
	}
}

func executeWorkerRequest(parentCtx context.Context, req WorkerRequest, payload []byte) WorkerResponse {
	// Test-only hang hook for AC-TXT-08: deliberately ignores ctx to prove the parent Pool
	// hard-kills an unresponsive container parser process without leaking processes/goroutines.
	if req.TestHangMS > 0 {
		time.Sleep(time.Duration(req.TestHangMS) * time.Millisecond)
	}

	softTimeout := DefaultSoftTimeout
	if req.SoftTimeoutMS > 0 {
		softTimeout = time.Duration(req.SoftTimeoutMS) * time.Millisecond
	}
	ectx, cancel := context.WithTimeout(parentCtx, softTimeout)
	defer cancel()

	var res *ExtractResult
	switch req.FormatID {
	case "pdf":
		res = ExtractPDFBytes(ectx, payload, req.TotalBytes, req.MaxTextBytes)
	case "ooxml":
		res = ExtractOOXMLBytes(ectx, req.Extension, payload, req.TotalBytes, req.MaxTextBytes, req.Caps)
	case "html":
		res = ExtractHTMLBytes(ectx, payload, req.TotalBytes, req.RawTruncated, req.Encoding, req.MaxTextBytes)
	case "plain_text":
		res = ExtractPlainTextBytes(ectx, payload, req.TotalBytes, req.RawTruncated, req.Encoding, req.MaxTextBytes)
	default:
		res = &ExtractResult{
			Status:     StatusFormatUnsupported,
			Reason:     fmt.Sprintf("unknown worker format %q", req.FormatID),
			FormatID:   req.FormatID,
			TotalBytes: req.TotalBytes,
		}
	}

	if ectx.Err() == context.DeadlineExceeded && (res.Status == StatusCancelled || res.Status == StatusTimeout) {
		res.Status = StatusTimeout
		res.Reason = "extraction soft timeout exceeded"
	}

	return WorkerResponse{
		V:                workerProtocolVersion,
		ID:               req.ID,
		Status:           res.Status,
		Reason:           res.Reason,
		Text:             res.Text,
		FormatID:         res.FormatID,
		ExtractorID:      res.ExtractorID,
		ExtractorVersion: res.ExtractorVersion,
		EncodingUsed:     res.EncodingUsed,
		Truncated:        res.Truncated,
		IndexedBytes:     res.IndexedBytes,
		TotalBytes:       res.TotalBytes,
		HasVerifiedLines: res.HasVerifiedLines,
		Sections:         res.Sections,
	}
}
