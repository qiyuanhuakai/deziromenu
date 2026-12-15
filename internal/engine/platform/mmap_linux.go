//go:build linux

package platform

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

type linuxMappedFile struct {
	file *os.File
	size int64
	data []byte
}

// MapFileReadOnly memory-maps path read-only using real POSIX mmap(2) via golang.org/x/sys/unix.
// Unlike upstream seekfs content_mmap_other.go, this NEVER falls back to reading the entire file into the Go heap (PORT-004).
func MapFileReadOnly(path string) (MappedFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	size := info.Size()
	if size <= 0 {
		_ = f.Close()
		return nil, ErrEmptyFile
	}

	data, err := unix.Mmap(int(f.Fd()), 0, int(size), unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("mmap(%q): %w", path, err)
	}
	// Hint random access for posting/index lookups without failing if unsupported.
	_ = unix.Madvise(data, unix.MADV_RANDOM)

	return &linuxMappedFile{
		file: f,
		size: size,
		data: data,
	}, nil
}

func (m *linuxMappedFile) Data() []byte {
	if m == nil {
		return nil
	}
	return m.data
}

func (m *linuxMappedFile) Size() int64 {
	if m == nil {
		return 0
	}
	return m.size
}

// DiscardResident releases only this process's clean, file-backed pages.
// The mapping and file descriptor stay valid, so the next lookup can
// demand-page exactly the records it touches.
func (m *linuxMappedFile) DiscardResident() error {
	if m == nil || len(m.data) == 0 {
		return nil
	}
	return unix.Madvise(m.data, unix.MADV_DONTNEED)
}

func (m *linuxMappedFile) Close() error {
	if m == nil {
		return nil
	}
	var firstErr error
	if m.data != nil {
		if err := unix.Munmap(m.data); err != nil && firstErr == nil {
			firstErr = err
		}
		m.data = nil
	}
	if m.file != nil {
		if err := m.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		m.file = nil
	}
	return firstErr
}
