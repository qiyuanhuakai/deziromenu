package windows

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

type shellExecuteFunc func(hwnd windows.Handle, verb, file, args, cwd *uint16, show int32) error

// Both CreateProcess and os/exec can return ERROR_ELEVATION_REQUIRED. Only
// that explicit response to an interactive, absolute .exe launch is eligible
// for one system consent prompt. Never reinterpret access denied as a request
// for administrator rights or send arbitrary commands to a shell.
func finishExecutableLaunch(ctx context.Context, ref *model.ExecutableRef, err error, prompt shellExecuteFunc) error {
	if err == nil {
		return nil
	}
	if prompt != nil && errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) && filepath.IsAbs(ref.Path) && strings.EqualFold(filepath.Ext(ref.Path), ".exe") {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = promptExecutable(ref, prompt)
		if err == nil {
			return nil
		}
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return model.NewError(model.ErrCancelled, err.Error())
		}
	}
	// Keep the OS reason visible first, without os/exec's duplicate path.
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("%v (%s)", err, filepath.Base(ref.Path)))
}

func promptExecutable(ref *model.ExecutableRef, prompt shellExecuteFunc) error {
	file, err := windows.UTF16PtrFromString(ref.Path)
	if err != nil {
		return err
	}
	var params, dir *uint16
	if len(ref.Args) > 0 {
		// ShellExecute receives only argv[1:]. The first *argument* follows
		// normal Windows escaping, not ComposeCommandLine's rules for argv[0].
		args := make([]string, len(ref.Args))
		for i, arg := range ref.Args {
			args[i] = windows.EscapeArg(arg)
		}
		params, err = windows.UTF16PtrFromString(strings.Join(args, " "))
		if err != nil {
			return err
		}
	}
	if ref.CWD != "" {
		dir, err = windows.UTF16PtrFromString(ref.CWD)
		if err != nil {
			return err
		}
	}
	show := int32(windows.SW_SHOWNORMAL)
	if ref.HideTerminal && consoleExecutable(ref.Path) {
		show = windows.SW_HIDE
	}
	return prompt(0, windows.StringToUTF16Ptr("runas"), file, params, dir, show)
}
