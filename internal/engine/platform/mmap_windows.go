//go:build windows

package platform

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsMappedFile struct {
	file    *os.File
	mapping windows.Handle
	addr    uintptr
	size    int64
	data    []byte
}

// MapFileReadOnly memory-maps path read-only using Win32 CreateFileMapping + MapViewOfFile.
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

	mapping, err := windows.CreateFileMapping(windows.Handle(f.Fd()), nil, windows.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("CreateFileMapping(%q): %w", path, err)
	}

	addr, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_READ, 0, 0, 0)
	if err != nil {
		_ = windows.CloseHandle(mapping)
		_ = f.Close()
		return nil, fmt.Errorf("MapViewOfFile(%q): %w", path, err)
	}

	ptr := *(**byte)(unsafe.Pointer(&addr))
	data := unsafe.Slice(ptr, int(size))
	return &windowsMappedFile{
		file:    f,
		mapping: mapping,
		addr:    addr,
		size:    size,
		data:    data,
	}, nil
}

func (m *windowsMappedFile) Data() []byte {
	if m == nil {
		return nil
	}
	return m.data
}

func (m *windowsMappedFile) Size() int64 {
	if m == nil {
		return 0
	}
	return m.size
}

func (m *windowsMappedFile) Close() error {
	if m == nil {
		return nil
	}
	var firstErr error
	if m.addr != 0 {
		if err := windows.UnmapViewOfFile(m.addr); err != nil && firstErr == nil {
			firstErr = err
		}
		m.addr = 0
		m.data = nil
	}
	if m.mapping != 0 {
		if err := windows.CloseHandle(m.mapping); err != nil && firstErr == nil {
			firstErr = err
		}
		m.mapping = 0
	}
	if m.file != nil {
		if err := m.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		m.file = nil
	}
	return firstErr
}
