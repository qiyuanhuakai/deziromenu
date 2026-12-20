package core

import (
	"context"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ExtractPriority orders interactive query verification ahead of background indexing (Spec TXT-004).
type ExtractPriority int

const (
	PriorityBackground ExtractPriority = iota
	PriorityInteractive
)

// ExtractInput specifies a single bounded extraction request passed from engine/core to the extractor.
type ExtractInput struct {
	NativePath            string
	AllowedRoot           string
	Encoding              string
	FormatGroups          []string
	MaxPlainRawBytes      int64
	MaxPlainTextBytes     int64
	MaxContainerRawBytes  int64
	MaxContainerTextBytes int64
	Priority              ExtractPriority
}

// ExtractOutput is the normalized extraction result consumed by engine/core.
type ExtractOutput struct {
	Text             string
	Status           model.ContentDocStatus
	ErrorCode        model.ErrorCode
	Reason           string
	Truncated        bool
	IndexedBytes     int64
	TotalRawBytes    int64
	ExtractorID      string
	ExtractorVersion string
	DeviceID, FileID uint64
	Version          model.FileVersion
	PlainTextLines   bool
	RawResult        any // Opaque underlying extractor result passed back to BuildSnippets
}

// ContentExtractor decouples internal/engine/core from concrete extractor implementations
// while allowing seamless integration with internal/extractor.Pool (Spec §11.2, TXT-002..004).
type ContentExtractor interface {
	SupportedFormats() []model.FormatCapability
	SupportedEncodings() []string
	// Successful extraction must bind the text and version to the same
	// verified open handle. Search compares that version with the index.
	Extract(ctx context.Context, in ExtractInput) (*ExtractOutput, error)
	BuildSnippets(out *ExtractOutput, terms, phrases []string, maxSnippets int) []model.Snippet
	ActiveWorkers() int
	Close() error
}

// builtinFallbackExtractor provides basic UTF-8 plain text extraction when no external extractor pool is injected
// (primarily for isolated engine/core unit tests; production cmd/deziromenud injects internal/extractor.Pool).
type builtinFallbackExtractor struct{}

func NewBuiltinFallbackExtractor() ContentExtractor {
	return &builtinFallbackExtractor{}
}

func (b *builtinFallbackExtractor) SupportedFormats() []model.FormatCapability {
	return []model.FormatCapability{
		{
			FormatID:         "plain-text",
			Group:            "text",
			Extensions:       []string{"txt", "md", "go", "json", "yaml", "yml", "csv", "log"},
			ExtractorID:      "builtin-text",
			ExtractorVersion: "1.0.0",
			Supported:        true,
		},
	}
}

func (b *builtinFallbackExtractor) SupportedEncodings() []string {
	return []string{"utf-8"}
}

func (b *builtinFallbackExtractor) Extract(ctx context.Context, in ExtractInput) (*ExtractOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(in.NativePath), "."))
	switch ext {
	case "txt", "md", "go", "json", "yaml", "yml", "csv", "log", "toml", "ini", "py", "js", "ts", "rs", "c", "h", "cpp", "java", "sh", "ps1", "html", "htm", "xml":
	default:
		return &ExtractOutput{
			Status:           model.ContentStatusFormatUnsupported,
			ErrorCode:        model.ErrFormatUnsupported,
			Reason:           "unsupported format",
			ExtractorID:      "builtin-text",
			ExtractorVersion: "1.0.0",
		}, nil
	}

	maxRaw := in.MaxPlainRawBytes
	if maxRaw <= 0 {
		maxRaw = 8 << 20
	}
	vr, st, reason, err := extractor.OpenAndReadVerified(ctx, in.NativePath, in.AllowedRoot, maxRaw, false)
	if st != extractor.StatusOK {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if st == extractor.StatusCancelled {
			return nil, context.Canceled
		}
		// A per-file failure is a completed task. Keep its status so the
		// background worker can account for it and clear PendingExtract.
		if reason == "" && err != nil {
			reason = err.Error()
		}
		return &ExtractOutput{Status: st.ToModelStatus(), ErrorCode: st.ToErrorCode(), Reason: reason}, nil
	}
	raw, truncated := vr.Data, vr.RawTruncated
	version := vr.Version.ToModelVersion()
	// The fallback's existing on-disk fingerprint has no algorithm prefix.
	version.Fingerprint = strings.TrimPrefix(version.Fingerprint, "sha256:")
	// Truncate on valid UTF-8 boundary.
	textBytes := raw
	for len(textBytes) > 0 && !utf8.Valid(textBytes) {
		if len(textBytes) > 4 {
			textBytes = textBytes[:len(textBytes)-1]
			if len(raw)-len(textBytes) > 4 {
				return &ExtractOutput{
					Status:           model.ContentStatusEncodingUnsupported,
					ErrorCode:        model.ErrEncodingUnsupported,
					Reason:           "non-UTF-8 text without configured encoding",
					ExtractorID:      "builtin-text",
					ExtractorVersion: "1.0.0",
				}, nil
			}
		} else {
			return &ExtractOutput{
				Status:           model.ContentStatusEncodingUnsupported,
				ErrorCode:        model.ErrEncodingUnsupported,
				Reason:           "non-UTF-8 text",
				ExtractorID:      "builtin-text",
				ExtractorVersion: "1.0.0",
			}, nil
		}
	}

	status := model.ContentStatusIndexed
	reason = ""
	if truncated {
		status = model.ContentStatusTruncated
		reason = "plain text exceeded max raw byte cap; prefix indexed"
	}

	return &ExtractOutput{
		Text:             string(textBytes),
		Status:           status,
		Reason:           reason,
		Truncated:        truncated,
		IndexedBytes:     int64(len(raw)),
		TotalRawBytes:    vr.TotalBytes,
		ExtractorID:      "builtin-text",
		ExtractorVersion: "1.0.0",
		DeviceID:         vr.Version.DeviceID, FileID: vr.Version.FileID, Version: version,
		PlainTextLines: true,
	}, nil
}

// A reloaded shard has no in-process OS identifiers. In that case the
// verified size, mtime, ctime, covered length and fingerprint still have to
// match. A live extraction also rejects same-content file replacements.
func sameContentVersion(doc *model.ContentDocument, out *ExtractOutput) bool {
	if (doc.SourceDeviceID != 0 || doc.SourceFileID != 0) && (doc.SourceDeviceID != out.DeviceID || doc.SourceFileID != out.FileID) {
		return false
	}
	want, got := doc.SourceVersion, out.Version
	return want.Fingerprint != "" && want.Fingerprint == got.Fingerprint &&
		want.SizeBytes == got.SizeBytes && want.ModTimeUnixNano == got.ModTimeUnixNano &&
		want.ChangeTimeUnixNano == got.ChangeTimeUnixNano && want.CoveredBytes == got.CoveredBytes
}

func (b *builtinFallbackExtractor) BuildSnippets(out *ExtractOutput, terms, phrases []string, maxSnippets int) []model.Snippet {
	if out == nil || out.Text == "" || maxSnippets <= 0 {
		return nil
	}
	if maxSnippets > 2 {
		maxSnippets = 2
	}
	needles := make([]string, 0, len(phrases)+len(terms))
	for _, p := range phrases {
		if p != "" {
			needles = append(needles, FoldMatchKey(p))
		}
	}
	for _, t := range terms {
		if t != "" {
			needles = append(needles, FoldMatchKey(t))
		}
	}
	if len(needles) == 0 {
		return nil
	}

	folded := FoldMatchKey(out.Text)
	runes := []rune(out.Text)
	var snippets []model.Snippet
	usedWindows := make([][2]int, 0, maxSnippets)

	for _, needle := range needles {
		if len(snippets) >= maxSnippets {
			break
		}
		idx := strings.Index(folded, needle)
		if idx < 0 {
			continue
		}
		runeStart := utf8.RuneCountInString(folded[:idx])
		needleRunes := utf8.RuneCountInString(needle)
		winStart := runeStart - 60
		if winStart < 0 {
			winStart = 0
		}
		winEnd := winStart + 200
		if winEnd > len(runes) {
			winEnd = len(runes)
		}
		overlap := false
		for _, w := range usedWindows {
			if winStart < w[1] && winEnd > w[0] {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		usedWindows = append(usedWindows, [2]int{winStart, winEnd})
		text := string(runes[winStart:winEnd])
		hlStart := runeStart - winStart
		hlEnd := hlStart + needleRunes
		if hlEnd > len(runes[winStart:winEnd]) {
			hlEnd = len(runes[winStart:winEnd])
		}
		snip := model.Snippet{
			Text:       text,
			Highlights: []model.TextRange{{Start: hlStart, End: hlEnd}},
			Truncated:  out.Truncated,
		}
		if out.PlainTextLines {
			ln := 1 + strings.Count(string(runes[:runeStart]), "\n")
			snip.LineNumber = &ln
		}
		snippets = append(snippets, snip)
	}
	return snippets
}

func (b *builtinFallbackExtractor) ActiveWorkers() int { return 0 }
func (b *builtinFallbackExtractor) Close() error       { return nil }
