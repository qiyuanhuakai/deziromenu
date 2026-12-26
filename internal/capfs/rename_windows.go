package capfs

import (
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FILE_RENAME_INFORMATION. Leave the flags at zero (no replace) and
// bind both source and destination to the verified directory handle.
type fileRenameInformation struct {
	Flags  uint32
	Root   windows.Handle
	Length uint32
	Name   [255]uint16
}

func renameExclusive(dir *os.File, r Proposal) error {
	defer runtime.KeepAlive(dir)
	parent := windows.Handle(dir.Fd())
	old, err := windows.NewNTUnicodeString(filepath.Base(r.Path))
	if err != nil {
		return denied
	}
	attrs := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: old, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &attrs, &iosb, nil, 0, windows.FILE_SHARE_READ, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return renameSystemError(err)
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil {
		return denied
	}
	id := r.Expected
	if info.NumberOfLinks != 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || uint64(info.VolumeSerialNumber) != id.DeviceID ||
		uint64(info.FileIndexHigh)<<32|uint64(info.FileIndexLow) != id.ObjectID || info.LastWriteTime.Nanoseconds() != id.ModTimeUnixNano ||
		int64(info.FileSizeHigh)<<32|int64(info.FileSizeLow) != id.SizeBytes {
		return denied
	}
	var basic struct {
		Created, Accessed, Written, Changed int64
		Flags                               uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil ||
		(basic.Changed-116444736000000000)*100 != id.ChangeTimeUnixNano {
		return denied
	}
	name, err := windows.UTF16FromString(r.Name)
	if err != nil || len(name) < 2 || len(name) > 256 {
		return denied
	}
	buffer := fileRenameInformation{Root: parent, Length: uint32(len(name)-1) * 2}
	copy(buffer.Name[:], name[:len(name)-1])
	err = windows.NtSetInformationFile(h, &iosb, (*byte)(unsafe.Pointer(&buffer)), uint32(unsafe.Offsetof(buffer.Name))+buffer.Length, windows.FileRenameInformation)
	return renameSystemError(err)
}

func renameSystemError(err error) error {
	switch err {
	case windows.STATUS_OBJECT_NAME_COLLISION:
		return os.ErrExist
	case windows.STATUS_SHARING_VIOLATION, windows.STATUS_FILE_LOCK_CONFLICT, windows.STATUS_DELETE_PENDING:
		return errRenameBusy
	case windows.STATUS_ACCESS_DENIED, windows.STATUS_CANNOT_DELETE:
		return os.ErrPermission
	case windows.STATUS_OBJECT_NAME_NOT_FOUND, windows.STATUS_OBJECT_PATH_NOT_FOUND:
		return os.ErrNotExist
	}
	return err
}
