package extractor

import "context"

// ExtractPlainTextBytes decodes bounded plain-text bytes strictly per Spec TXT-002 and TXT-003.
// If rawTruncated is true (raw file exceeded MaxPlainRawBytes), it indexes the decoded prefix
// and records StatusTruncated + IndexedBytes + TotalBytes + Reason.
// Unknown non-UTF-8 bytes without a BOM or explicit directory encoding return StatusEncodingUnsupported.
func ExtractPlainTextBytes(ctx context.Context, raw []byte, totalBytes int64, rawTruncated bool, explicitEncoding string, maxTextBytes int64) (res *ExtractResult) {
	defer func() {
		if recover() != nil {
			res = &ExtractResult{
				Status:           StatusError,
				Reason:           "plain text extractor panic recovered",
				FormatID:         "plain_text",
				ExtractorID:      ExtractorIDText,
				ExtractorVersion: ExtractorVerText,
				TotalBytes:       totalBytes,
			}
		}
	}()

	if err := ctx.Err(); err != nil {
		return &ExtractResult{
			Status:           StatusCancelled,
			Reason:           err.Error(),
			FormatID:         "plain_text",
			ExtractorID:      ExtractorIDText,
			ExtractorVersion: ExtractorVerText,
			TotalBytes:       totalBytes,
		}
	}

	maxText := clampCap(maxTextBytes, DefaultMaxPlainTextBytes, HardMaxTextBytes)
	decoded, encUsed, st, reason := DecodeTextStrict(raw, explicitEncoding, rawTruncated)
	if st != StatusOK {
		return &ExtractResult{
			Status:           st,
			Reason:           reason,
			FormatID:         "plain_text",
			ExtractorID:      ExtractorIDText,
			ExtractorVersion: ExtractorVerText,
			EncodingUsed:     encUsed,
			TotalBytes:       totalBytes,
		}
	}

	truncated := rawTruncated
	if rawTruncated {
		reason = "plain text truncated at raw byte limit"
	}
	if int64(len(decoded)) > maxText {
		var cut bool
		decoded, cut = TruncateUTF8(decoded, int(maxText))
		if cut {
			truncated = true
			if reason == "" {
				reason = "extracted text truncated at text byte limit"
			}
		}
	}

	finalStatus := StatusOK
	if truncated {
		finalStatus = StatusTruncated
	}
	return &ExtractResult{
		Text:             decoded,
		Status:           finalStatus,
		Reason:           reason,
		FormatID:         "plain_text",
		ExtractorID:      ExtractorIDText,
		ExtractorVersion: ExtractorVerText,
		EncodingUsed:     encUsed,
		Truncated:        truncated,
		IndexedBytes:     int64(len(raw)),
		TotalBytes:       totalBytes,
		HasVerifiedLines: true,
	}
}
