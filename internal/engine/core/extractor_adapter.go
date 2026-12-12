package core

import (
	"context"
	"fmt"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ExtractorPoolAdapter adapts internal/extractor.Pool to core.ContentExtractor,
// giving engine/core killable worker governance, PDF/OOXML/HTML/text extraction,
// encoding policies, and handle-bound SHA-256 freshness verification (Spec TXT-002..005).
type ExtractorPoolAdapter struct {
	pool *extractor.Pool

	mu       sync.RWMutex
	identMap map[string]struct{ dev, fid uint64 }
}

// NewExtractorPoolAdapter wraps an *extractor.Pool as a core.ContentExtractor.
func NewExtractorPoolAdapter(pool *extractor.Pool) *ExtractorPoolAdapter {
	if pool == nil {
		pool = extractor.NewPool(extractor.DefaultPoolConfig())
	}
	return &ExtractorPoolAdapter{
		pool:     pool,
		identMap: make(map[string]struct{ dev, fid uint64 }),
	}
}

func (a *ExtractorPoolAdapter) SupportedFormats() []model.FormatCapability {
	return a.pool.ModelFormatCapabilities()
}

func (a *ExtractorPoolAdapter) SupportedEncodings() []string {
	return a.pool.SupportedEncodings()
}

func (a *ExtractorPoolAdapter) Extract(ctx context.Context, in ExtractInput) (*ExtractOutput, error) {
	prio := extractor.PriorityBackground
	if in.Priority == PriorityInteractive {
		prio = extractor.PriorityInteractive
	}

	// Pass raw/text caps cleanly; extractor applies container vs plain defaults when 0.
	spec, _ := extractor.LookupFormat(in.NativePath, nil, in.FormatGroups)
	maxRaw := in.MaxPlainRawBytes
	maxText := in.MaxPlainTextBytes
	if spec.Container {
		maxRaw = in.MaxContainerRawBytes
		maxText = in.MaxContainerTextBytes
	}

	res, err := a.pool.Extract(ctx, extractor.ExtractRequest{
		NativePath:    in.NativePath,
		AllowedRoot:   in.AllowedRoot,
		Encoding:      in.Encoding,
		AllowedGroups: in.FormatGroups,
		MaxRawBytes:   maxRaw,
		MaxTextBytes:  maxText,
		Priority:      prio,
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, nil
	}

	if res.Version.DeviceID != 0 || res.Version.FileID != 0 {
		a.mu.Lock()
		a.identMap[in.NativePath] = struct{ dev, fid uint64 }{
			dev: res.Version.DeviceID,
			fid: res.Version.FileID,
		}
		a.mu.Unlock()
	}

	return &ExtractOutput{
		Text:             res.Text,
		Status:           res.Status.ToModelStatus(),
		ErrorCode:        res.Status.ToErrorCode(),
		Reason:           res.Reason,
		Truncated:        res.Truncated,
		IndexedBytes:     res.IndexedBytes,
		TotalRawBytes:    res.TotalBytes,
		ExtractorID:      res.ExtractorID,
		ExtractorVersion: res.ExtractorVersion,
		Version:          res.Version.ToModelVersion(),
		PlainTextLines:   res.HasVerifiedLines,
		RawResult:        res,
	}, nil
}

func (a *ExtractorPoolAdapter) VerifyVersion(ctx context.Context, nativePath, allowedRoot string, expected model.FileVersion) (bool, model.FileVersion, error) {
	a.mu.RLock()
	ident, hasIdent := a.identMap[nativePath]
	a.mu.RUnlock()

	expInfo := extractor.FileVersionInfo{
		DeviceID:       ident.dev,
		FileID:         ident.fid,
		Size:           expected.SizeBytes,
		ModUnixNano:    expected.ModTimeUnixNano,
		ChangeUnixNano: expected.ChangeTimeUnixNano,
		Fingerprint:    expected.Fingerprint,
		CoveredBytes:   expected.CoveredBytes,
	}

	match, cur, st, reason := a.pool.VerifyVersion(ctx, nativePath, allowedRoot, expInfo)
	if st != extractor.StatusOK && st != extractor.StatusMutatedDuringRead {
		return false, model.FileVersion{}, fmt.Errorf("%s: %s", st, reason)
	}
	curModel := cur.ToModelVersion()
	if hasIdent {
		return match, curModel, nil
	}
	// If engine restarted from disk manifest without in-memory dev/fid cache, verify size, mtime, ctime, and SHA-256 fingerprint.
	fresh := cur.Size == expected.SizeBytes &&
		cur.ModUnixNano == expected.ModTimeUnixNano &&
		cur.ChangeUnixNano == expected.ChangeTimeUnixNano &&
		cur.Fingerprint == expected.Fingerprint
	return fresh, curModel, nil
}

func (a *ExtractorPoolAdapter) BuildSnippets(out *ExtractOutput, terms, phrases []string, maxSnippets int) []model.Snippet {
	if out == nil {
		return nil
	}
	if rawRes, ok := out.RawResult.(*extractor.ExtractResult); ok && rawRes != nil {
		return a.pool.BuildSnippets(rawRes, terms, phrases, maxSnippets)
	}
	return a.pool.BuildSnippets(&extractor.ExtractResult{
		Text:             out.Text,
		Truncated:        out.Truncated,
		HasVerifiedLines: out.PlainTextLines,
	}, terms, phrases, maxSnippets)
}

func (a *ExtractorPoolAdapter) ActiveWorkers() int {
	return a.pool.ActiveWorkers()
}

func (a *ExtractorPoolAdapter) Close() error {
	return a.pool.Close()
}
