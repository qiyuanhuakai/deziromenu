package worker

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"unsafe"
)

func configure(cmd *exec.Cmd) {
	cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// No request goes into the pipe until the job is bound. A host crash also
// closes the non-inheritable job handle.
func contain(cmd *exec.Cmd) (func(), func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, err
	}
	closeJob := func() { windows.CloseHandle(job) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	limits.BasicLimitInformation.ActiveProcessLimit = 1
	// The Git-only helper may spawn the selected binary and the Windows
	// Git launcher may start its native executable. The Lua and preview
	// workers still cannot create children.
	if len(cmd.Args) == 2 && cmd.Args[1] == GitVersionMethod {
		limits.BasicLimitInformation.ActiveProcessLimit = 3
	}
	limits.ProcessMemoryLimit = 384 << 20
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		closeJob()
		return nil, nil, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		closeJob()
		return nil, nil, err
	}
	return func() { _ = windows.TerminateJobObject(job, 1) }, closeJob, nil
}

// ElevatedHost guards the launcher boundary. The NTFS controller is never
// used for running an extension or its authorized host actions.
func ElevatedHost() bool { return windows.GetCurrentProcessToken().IsElevated() }
