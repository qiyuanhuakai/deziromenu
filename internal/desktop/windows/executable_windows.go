package windows

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

// Read just the fixed DOS and PE headers, never load or execute anything
// during detection. PE32/PE32+ both store Subsystem at optional header +68.
func consoleExecutable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var dos [64]byte
	if _, err := f.ReadAt(dos[:], 0); err != nil || string(dos[:2]) != "MZ" {
		return false
	}
	offset := int64(binary.LittleEndian.Uint32(dos[60:]))
	var pe [24 + 70]byte
	if offset < 64 {
		return false
	}
	if _, err := f.ReadAt(pe[:], offset); err != nil || string(pe[:4]) != "PE\x00\x00" {
		return false
	}
	if binary.LittleEndian.Uint16(pe[20:]) < 70 {
		return false
	}
	magic := binary.LittleEndian.Uint16(pe[24:])
	return (magic == 0x10b || magic == 0x20b) && binary.LittleEndian.Uint16(pe[24+68:]) == 3 // IMAGE_SUBSYSTEM_WINDOWS_CUI
}

func configureHiddenCmd(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

func wantsConsole(ref *model.ExecutableRef) bool {
	return ref.RequiresTerminal || (!ref.HideTerminal && consoleExecutable(ref.Path))
}

func launchExecutable(ref *model.ExecutableRef) error {
	if !wantsConsole(ref) {
		cmd := exec.Command(ref.Path, ref.Args...)
		cmd.Dir = ref.CWD
		configureHiddenCmd(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}

	// os/exec sets STARTF_USESTDHANDLES to NUL for nil streams even with
	// CREATE_NEW_CONSOLE. Let Windows initialize all three console handles.
	// Use the exact image and argv, without a shell or inherited handles.
	exe, err := filepath.Abs(ref.Path)
	if err != nil {
		return err
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, ref.Args...)))
	if err != nil {
		return err
	}
	var dir *uint16
	if ref.CWD != "" {
		dir, err = windows.UTF16PtrFromString(ref.CWD)
		if err != nil {
			return err
		}
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err = windows.CreateProcess(app, line, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, dir, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
