// Adapted from seekfs v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef), MIT License,
// Copyright (c) 2026 seekfs contributors. Enhanced for DeziroMenu with verifiable per-page
// SectionSpans and structured classification (encrypted, scanned/no-text, corrupted, undecodable).

package extractor

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

// ExtractPDFBytes extracts the readable text layer and verifiable 1-based page spans
// from bounded PDF bytes (Spec TXT-002, TXT-003, AC-TXT-02, AC-TXT-03).
//
// Guarantees:
//   - Text layer only (no OCR claims).
//   - Never fakes source line numbers (HasVerifiedLines is always false).
//   - Cleanly classifies encrypted, scanned/image-only (no text layer), corrupted, and undecodable PDFs.
//   - Bounds filter decompression, object graph resolution, CMap entries, and output UTF-8 bytes.
func ExtractPDFBytes(ctx context.Context, raw []byte, totalBytes int64, maxTextBytes int64) (res *ExtractResult) {
	defer func() {
		if recover() != nil {
			res = &ExtractResult{
				Status:           StatusCorrupted,
				Reason:           "pdf extractor panic recovered (malformed pdf)",
				FormatID:         "pdf",
				ExtractorID:      ExtractorIDPDF,
				ExtractorVersion: ExtractorVerPDF,
				TotalBytes:       totalBytes,
			}
		}
	}()

	if err := ctx.Err(); err != nil {
		return &ExtractResult{
			Status:           StatusCancelled,
			Reason:           err.Error(),
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	if !bytes.HasPrefix(raw, []byte("%PDF-")) {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "invalid PDF: missing %PDF- header",
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	maxText := clampCap(maxTextBytes, DefaultMaxContainerTextBytes, HardMaxTextBytes)
	maxStreamOut := clampCap(int64(len(raw))*4, DefaultMaxContainerRawBytes, HardMaxRawBytes)

	doc, ok := pdfLoadDoc(ctx, raw, maxStreamOut, maxText)
	if !ok {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "corrupted or malformed PDF structure (xref/trailer invalid)",
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	if doc.encrypted {
		return &ExtractResult{
			Status:           StatusEncrypted,
			Reason:           "encrypted PDF (decryption not supported)",
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	pages := doc.collectPages()
	if len(pages) == 0 {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "corrupted PDF: no valid pages found",
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	tw := newPDFTextWriter(maxText)
	var sections []SectionSpan
	stats := pdfExtractStats{}

	for i, pg := range pages {
		if err := ctx.Err(); err != nil {
			return &ExtractResult{
				Status:           StatusCancelled,
				Reason:           err.Error(),
				FormatID:         "pdf",
				ExtractorID:      ExtractorIDPDF,
				ExtractorVersion: ExtractorVerPDF,
				TotalBytes:       totalBytes,
			}
		}
		if tw.done() {
			break
		}
		if len(tw.out) > 0 {
			tw.newline()
		}
		startByte := len(tw.out)
		if err := doc.extractPageText(pg, tw, &stats); err != nil {
			return &ExtractResult{
				Status:           StatusCancelled,
				Reason:           err.Error(),
				FormatID:         "pdf",
				ExtractorID:      ExtractorIDPDF,
				ExtractorVersion: ExtractorVerPDF,
				TotalBytes:       totalBytes,
			}
		}
		endByte := len(tw.out)
		// Trim leading newline belonging to page separator from this page's span start.
		if startByte < endByte && tw.out[startByte] == '\n' {
			startByte++
		}
		if endByte > startByte {
			pageNum := i + 1
			sections = append(sections, SectionSpan{
				Kind:      "page",
				Page:      pageNum,
				Label:     fmt.Sprintf("Page %d", pageNum),
				StartByte: startByte,
				EndByte:   endByte,
			})
		}
	}

	if len(strings.TrimSpace(string(tw.out))) == 0 {
		// Distinguish undecodable (filter failure or text ops with unmapped CID/font) vs scanned/image-only.
		if stats.hadFilterError || stats.hadUnmappedText {
			return &ExtractResult{
				Status:           StatusUndecodable,
				Reason:           "PDF text layer could not be decoded (unsupported filter or font mapping)",
				FormatID:         "pdf",
				ExtractorID:      ExtractorIDPDF,
				ExtractorVersion: ExtractorVerPDF,
				TotalBytes:       totalBytes,
			}
		}
		return &ExtractResult{
			Status:           StatusScannedNoText,
			Reason:           "scanned or image-only PDF (no extractable text layer; OCR not supported)",
			FormatID:         "pdf",
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			TotalBytes:       totalBytes,
		}
	}

	text, cut := TruncateUTF8(string(tw.out), int(maxText))
	truncated := tw.truncated || cut
	sections = clampSections(sections, len(text))

	finalStatus := StatusOK
	reason := ""
	if truncated {
		finalStatus = StatusTruncated
		reason = "pdf extracted text truncated at text byte limit"
	}
	return &ExtractResult{
		Text:             text,
		Status:           finalStatus,
		Reason:           reason,
		FormatID:         "pdf",
		ExtractorID:      ExtractorIDPDF,
		ExtractorVersion: ExtractorVerPDF,
		EncodingUsed:     "utf-8",
		Truncated:        truncated,
		IndexedBytes:     int64(len(raw)),
		TotalBytes:       totalBytes,
		HasVerifiedLines: false,
		Sections:         sections,
	}
}
