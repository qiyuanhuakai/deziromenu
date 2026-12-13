package protocol_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func TestFrameRoundTripRequestResponseEvent(t *testing.T) {
	req, err := protocol.NewRequest("q-42", protocol.MethodSearch, protocol.SearchParams{
		QuerySequence: 42,
		Scope:         model.ScopeFiles,
		Query: model.QueryAST{
			Terms:   []string{"报告"},
			Filters: model.QueryFilters{Extensions: []string{"pdf"}},
		},
		Sort:       model.SortRelevance,
		Limit:      50,
		DeadlineMS: 1500,
	})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := protocol.NewResponse("q-42", protocol.SearchResult{
		RequestID:     "q-42",
		QuerySequence: 42,
		Provider:      "files",
		Completion:    model.CompletionComplete,
	})
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	ev, err := protocol.NewEvent(protocol.EventIndexStatus, 9, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateReady,
	})
	if err != nil {
		t.Fatalf("NewEvent: %v", err)
	}

	var buf bytes.Buffer
	for _, f := range []protocol.Frame{req, resp, ev} {
		if err := protocol.WriteFrame(&buf, f); err != nil {
			t.Fatalf("WriteFrame: %v", err)
		}
	}

	fr := protocol.NewFrameReader(&buf)
	f1, err := fr.ReadFrame()
	if err != nil || f1.Kind() != protocol.FrameRequest || f1.Method != protocol.MethodSearch || f1.ID != "q-42" {
		t.Fatalf("unexpected frame 1: %+v, err=%v", f1, err)
	}
	var sp protocol.SearchParams
	if err := f1.UnmarshalParams(&sp); err != nil || sp.QuerySequence != 42 || len(sp.Query.Terms) != 1 || sp.Query.Terms[0] != "报告" {
		t.Fatalf("unexpected decoded SearchParams: %+v, err=%v", sp, err)
	}

	f2, err := fr.ReadFrame()
	if err != nil || f2.Kind() != protocol.FrameResponse || f2.ID != "q-42" {
		t.Fatalf("unexpected frame 2: %+v, err=%v", f2, err)
	}
	var sr protocol.SearchResult
	if err := f2.UnmarshalResult(&sr); err != nil || sr.Completion != model.CompletionComplete {
		t.Fatalf("unexpected decoded SearchResult: %+v, err=%v", sr, err)
	}

	f3, err := fr.ReadFrame()
	if err != nil || f3.Kind() != protocol.FrameEvent || f3.Event != protocol.EventIndexStatus || f3.Seq != 9 {
		t.Fatalf("unexpected frame 3: %+v, err=%v", f3, err)
	}
}

func TestFrameSizeCapAndValidation(t *testing.T) {
	oversized := strings.Repeat("a", protocol.MaxFrameBytes+10)
	f, _ := protocol.NewRequest("big", protocol.MethodSearch, map[string]string{"raw": oversized})
	if _, err := protocol.EncodeFrame(f); !errors.Is(err, protocol.ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge on encode, got %v", err)
	}

	rawLine := []byte(`{"v":1,"id":"1","method":"hello","params":{"x":"` + oversized + `"}}` + "\n")
	fr := protocol.NewFrameReader(bytes.NewReader(rawLine))
	if _, err := fr.ReadFrame(); !errors.Is(err, protocol.ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge on read, got %v", err)
	}

	// Protocol version mismatch
	badVer := []byte(`{"v":99,"id":"1","method":"hello"}` + "\n")
	_, err := protocol.DecodeFrame(badVer)
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != model.ErrProtocolMismatch {
		t.Fatalf("expected ErrProtocolMismatch, got %v", err)
	}

	// Invalid UTF-8 rejected
	badUTF8 := []byte{0x7b, 0xff, 0x7d}
	if _, err := protocol.DecodeFrame(badUTF8); !errors.Is(err, protocol.ErrInvalidUTF8) {
		t.Fatalf("expected ErrInvalidUTF8, got %v", err)
	}
}

func TestSearchParamsDefaultsAndClamping(t *testing.T) {
	req := (protocol.SearchParams{
		Scope: model.ScopeContent,
		Limit: 999,
	}).ToSearchRequest("r-1")
	if req.Limit != protocol.MaxBatchLimit {
		t.Fatalf("expected limit clamped to %d, got %d", protocol.MaxBatchLimit, req.Limit)
	}
	if req.DeadlineMS != 20000 {
		t.Fatalf("expected default content deadline 20000ms, got %d", req.DeadlineMS)
	}
	if req.Sort != model.SortRelevance {
		t.Fatalf("expected default sort relevance, got %s", req.Sort)
	}
}
