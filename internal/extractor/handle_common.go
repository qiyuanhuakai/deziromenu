package extractor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Windows cloud placeholder / offline file attribute flags (Spec TXT-003).
// Defined in handle_common.go so cross-platform tests can verify attribute classification.
const (
	WinFileAttrOffline            uint32 = 0x00001000
	WinFileAttrRecallOnOpen       uint32 = 0x00040000
	WinFileAttrRecallOnDataAccess uint32 = 0x00400000
	WinFileFlagOpenNoRecall       uint32 = 0x00100000
)

// IsCloudPlaceholderAttributes reports whether Win32 file attributes indicate a cloud
// placeholder / offline file that MUST NOT be hydrated during indexing (Spec TXT-003).
func IsCloudPlaceholderAttributes(attrs uint32) bool {
	const mask = WinFileAttrOffline | WinFileAttrRecallOnOpen | WinFileAttrRecallOnDataAccess
	return attrs&mask != 0
}

// VerifiedRead holds raw bytes read from a verified open handle/FD along with identity and fingerprint.
type VerifiedRead struct {
	Data         []byte
	RawTruncated bool
	TotalBytes   int64
	Version      FileVersionInfo
}

// handleMeta is the platform-extracted identity/version snapshot of an open handle/FD.
type handleMeta struct {
	DeviceID       uint64
	FileID         uint64
	Size           int64
	ModUnixNano    int64
	ChangeUnixNano int64
	IsDir          bool
	IsOffline      bool
	ResolvedPath   string
}

func (m handleMeta) sameIdentityAndVersion(other handleMeta) bool {
	return m.DeviceID == other.DeviceID &&
		m.FileID == other.FileID &&
		m.Size == other.Size &&
		m.ModUnixNano == other.ModUnixNano &&
		m.ChangeUnixNano == other.ChangeUnixNano
}

// testBeforeReadHook is a test-only seam invoked between pre-read stat and reading bytes
// so unit tests can deterministically simulate concurrent mutation during read (AC-TXT-09).
var testBeforeReadHook func(path string, attempt int)

// OpenAndReadVerified opens path once via platform-safe no-recall handle/FD semantics,
// checks cloud-placeholder status and AllowedRoot scope bound to the opened handle,
// reads up to maxRead bytes while computing SHA-256 over the covered bytes, and verifies
// handle/FD identity, size, mtime, and ctime before and after the read.
//
// If rejectOverCap is true (containers: PDF/OOXML), files with Size > maxRead are skipped
// with StatusSizeExceeded WITHOUT reading or truncating container bytes (Spec TXT-003).
// If the file mutates during read, it aborts and retries up to DefaultMutatedReadRetries times.
func OpenAndReadVerified(ctx context.Context, path, allowedRoot string, maxRead int64, rejectOverCap bool) (*VerifiedRead, Status, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, StatusCancelled, "context cancelled before open", err
	}
	if maxRead <= 0 {
		maxRead = DefaultMaxPlainRawBytes
	}

	var lastMutatedReason string
	for attempt := 0; attempt <= DefaultMutatedReadRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, StatusCancelled, "context cancelled during read retry", err
		}

		f, metaBefore, status, reason, err := openHandleVerified(path, allowedRoot)
		if status != StatusOK {
			return nil, status, reason, err
		}

		if metaBefore.IsOffline {
			_ = f.Close()
			return nil, StatusContentNotLocal, "content not local (cloud placeholder / offline file)", nil
		}
		if metaBefore.IsDir {
			_ = f.Close()
			return nil, StatusFormatUnsupported, "path is a directory", nil
		}
		if rejectOverCap && metaBefore.Size > maxRead {
			_ = f.Close()
			return &VerifiedRead{
				TotalBytes: metaBefore.Size,
				Version: FileVersionInfo{
					DeviceID:       metaBefore.DeviceID,
					FileID:         metaBefore.FileID,
					Size:           metaBefore.Size,
					ModUnixNano:    metaBefore.ModUnixNano,
					ChangeUnixNano: metaBefore.ChangeUnixNano,
				},
			}, StatusSizeExceeded, "container raw file size exceeds configured limit", nil
		}

		if hook := testBeforeReadHook; hook != nil {
			hook(path, attempt)
		}

		data, fp, rawTruncated, readStatus, readReason, readErr := readBoundedAndHash(ctx, f, metaBefore.Size, maxRead)
		if readStatus != StatusOK {
			_ = f.Close()
			return nil, readStatus, readReason, readErr
		}

		metaAfter, statErr := statOpenHandle(f)
		_ = f.Close()
		if statErr != nil {
			lastMutatedReason = "post-read handle stat failed: " + statErr.Error()
			continue
		}

		// Verify handle identity, size, mtime, and ctime did not change during the read.
		if !metaBefore.sameIdentityAndVersion(metaAfter) {
			lastMutatedReason = "file mutated during read (handle version mismatch)"
			continue
		}

		// Verify the path still resolves to the exact same object (detects atomic rename/symlink swap).
		if same, checkErr := pathMatchesHandle(path, metaAfter); checkErr != nil || !same {
			lastMutatedReason = "path target replaced during read (identity mismatch)"
			continue
		}

		// If the file grew past maxRead between stat and read on a container, never truncate.
		if rejectOverCap && int64(len(data)) != metaAfter.Size {
			lastMutatedReason = "container byte length diverged from verified size"
			continue
		}

		return &VerifiedRead{
			Data:         data,
			RawTruncated: rawTruncated,
			TotalBytes:   metaAfter.Size,
			Version: FileVersionInfo{
				DeviceID:       metaAfter.DeviceID,
				FileID:         metaAfter.FileID,
				Size:           metaAfter.Size,
				ModUnixNano:    metaAfter.ModUnixNano,
				ChangeUnixNano: metaAfter.ChangeUnixNano,
				Fingerprint:    fp,
				CoveredBytes:   int64(len(data)),
			},
		}, StatusOK, "", nil
	}

	return nil, StatusMutatedDuringRead, lastMutatedReason, nil
}

// VerifyVersion checks whether the file at path still matches expected handle-bound identity,
// size, mtime/ctime, AND SHA-256 fingerprint of the covered bytes (Spec TXT-003, TXT-005, AC-TXT-09).
// Detects same-size + preserved-mtime modifications reliably via content fingerprinting.
func VerifyVersion(ctx context.Context, path, allowedRoot string, expected FileVersionInfo) (match bool, current FileVersionInfo, status Status, reason string) {
	maxBytes := expected.CoveredBytes
	if maxBytes <= 0 {
		maxBytes = expected.Size
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxPlainRawBytes
	}
	if maxBytes > HardMaxRawBytes {
		maxBytes = HardMaxRawBytes
	}

	vr, st, rsn, _ := OpenAndReadVerified(ctx, path, allowedRoot, maxBytes, false)
	if st != StatusOK {
		return false, FileVersionInfo{}, st, rsn
	}
	current = vr.Version
	if !expected.EqualVersion(current) {
		return false, current, StatusMutatedDuringRead, "file identity, metadata, or content fingerprint changed"
	}
	return true, current, StatusOK, ""
}

func readBoundedAndHash(ctx context.Context, f *os.File, expectedSize, maxRead int64) (data []byte, fingerprint string, rawTruncated bool, status Status, reason string, err error) {
	want := expectedSize
	if want > maxRead {
		want = maxRead
		rawTruncated = true
	}
	if want < 0 {
		want = 0
	}

	capHint := want
	if capHint > 1<<20 {
		capHint = 1 << 20
	}
	buf := make([]byte, 0, capHint)
	chunk := make([]byte, 32<<10)
	h := sha256.New()

	var total int64
	for total < maxRead {
		if err := ctx.Err(); err != nil {
			return nil, "", false, StatusCancelled, "context cancelled while reading file", err
		}
		toRead := int64(len(chunk))
		if rem := maxRead - total; rem < toRead {
			toRead = rem
		}
		n, rerr := f.Read(chunk[:toRead])
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			_, _ = h.Write(chunk[:n])
			total += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if isPermissionError(rerr) {
				return nil, "", false, StatusPermissionDenied, rerr.Error(), rerr
			}
			return nil, "", false, StatusError, rerr.Error(), rerr
		}
		if n == 0 {
			break
		}
	}

	// If we filled maxRead, check whether more bytes exist (file grew or was > maxRead).
	if total == maxRead && !rawTruncated {
		var probe [1]byte
		n, _ := f.Read(probe[:])
		if n > 0 {
			rawTruncated = true
		}
	}

	fp := "sha256:" + hex.EncodeToString(h.Sum(nil))
	return buf, fp, rawTruncated, StatusOK, "", nil
}

func isPermissionError(err error) bool {
	return errors.Is(err, os.ErrPermission)
}

// isPathWithinRoot checks whether targetPath is strictly equal to or inside allowedRoot.
// Both paths are expected to be cleaned, resolved native paths.
func isPathWithinRoot(targetPath, allowedRoot string, caseInsensitive bool) bool {
	if allowedRoot == "" {
		return true
	}
	cleanTarget := filepath.Clean(targetPath)
	cleanRoot := filepath.Clean(allowedRoot)
	if caseInsensitive {
		cleanTarget = strings.ToLower(cleanTarget)
		cleanRoot = strings.ToLower(cleanRoot)
	}
	if cleanTarget == cleanRoot {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(cleanRoot, sep) {
		cleanRoot += sep
	}
	return strings.HasPrefix(cleanTarget, cleanRoot)
}
