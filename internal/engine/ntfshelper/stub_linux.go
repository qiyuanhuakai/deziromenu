//go:build !windows

package ntfshelper

import (
	"context"
	"net"
)

// IsCurrentProcessElevated always returns false on non-Windows platforms.
func IsCurrentProcessElevated() bool { return false }

// IsHelperBinaryInstalled always returns false on non-Windows platforms.
func IsHelperBinaryInstalled() bool { return false }

// ListenHelperPipe is Windows-only; returns ErrUnsupportedPlatform on Linux.
func ListenHelperPipe(pipeName string) (net.Listener, error) {
	return nil, ErrUnsupportedPlatform
}

// DialHelperPipe is Windows-only; returns ErrUnsupportedPlatform on Linux.
func DialHelperPipe(ctx context.Context, pipeName string) (net.Conn, error) {
	return nil, ErrUnsupportedPlatform
}

type stubVolumeBackend struct{}

// NewDefaultVolumeBackend returns a non-Windows stub returning ErrUnsupportedPlatform.
func NewDefaultVolumeBackend() VolumeBackend { return &stubVolumeBackend{} }

func (s *stubVolumeBackend) IsElevated() bool { return false }

func (s *stubVolumeBackend) EnumRoot(
	ctx context.Context,
	volume string,
	rootPath string,
	excludePaths []string,
	batchSize int,
	caller CallerSession,
	cache *BoundedFRNCache,
	emit func(EnumRootBatch) error,
) error {
	return ErrUnsupportedPlatform
}

func (s *stubVolumeBackend) ReadJournal(
	ctx context.Context,
	volume string,
	rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller CallerSession,
	cache *BoundedFRNCache,
) (ReadJournalResult, error) {
	return ReadJournalResult{}, ErrUnsupportedPlatform
}
