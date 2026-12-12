package appcore

import (
	"context"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// EngineClient is the narrow RPC/subscription boundary between AppCore and the local engine
// (implemented by internal/client or a mock in headless tests, Spec §11.2, §13.1).
type EngineClient interface {
	Hello(ctx context.Context) (*protocol.HelloResult, error)
	Search(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error)
	Cancel(ctx context.Context, params protocol.CancelParams) error
	SourcesList(ctx context.Context) (*protocol.SourcesListResult, error)
	SourcesAdd(ctx context.Context, params protocol.SourcesAddParams) (*protocol.SourcesAddResult, error)
	SourcesUpdate(ctx context.Context, params protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error)
	SourcesRemove(ctx context.Context, params protocol.SourcesRemoveParams) (*protocol.SourcesRemoveResult, error)
	IndexStatus(ctx context.Context, sourceID string) (*protocol.IndexStatusResult, error)
	IndexPause(ctx context.Context, sourceID string) (*protocol.IndexControlResult, error)
	IndexResume(ctx context.Context, sourceID string) (*protocol.IndexControlResult, error)
	IndexRebuild(ctx context.Context, sourceID string, scope string) (*protocol.IndexControlResult, error)
	ContentConfigure(ctx context.Context, params protocol.ContentConfigureParams) (*protocol.ContentConfigureResult, error)
	ContentClear(ctx context.Context, sourceID string) (*protocol.ContentClearResult, error)
	DiagnosticsSummary(ctx context.Context, includeUnsanitized bool) (*model.DiagnosticsSummary, error)
	DaemonStop(ctx context.Context, reason string) (*protocol.DaemonStopResult, error)
	// Subscribe streams engine events to onEvent until ctx is cancelled or the connection closes.
	Subscribe(ctx context.Context, lastSeq uint64, onEvent func(protocol.Frame)) (*protocol.SubscribeResult, error)
}

// engineMemoryTrimmer / engineMemoryTrimmerWithParams are optional EngineClient extensions
// invoked during Low-Memory Mode panel hide (v0.1.2).
type engineMemoryTrimmer interface {
	TrimMemory(ctx context.Context) (*protocol.MemoryTrimResult, error)
}

type engineMemoryTrimmerWithParams interface {
	TrimMemory(ctx context.Context, params protocol.MemoryTrimParams) (*protocol.MemoryTrimResult, error)
}

func callEngineTrimMemory(ctx context.Context, eng EngineClient) (*protocol.MemoryTrimResult, error) {
	if eng == nil {
		return nil, nil
	}
	if t, ok := eng.(engineMemoryTrimmer); ok {
		return t.TrimMemory(ctx)
	}
	if t, ok := eng.(engineMemoryTrimmerWithParams); ok {
		return t.TrimMemory(ctx, protocol.MemoryTrimParams{
			ClearCaches:    true,
			TrimWorkingSet: true,
		})
	}
	return nil, nil
}
