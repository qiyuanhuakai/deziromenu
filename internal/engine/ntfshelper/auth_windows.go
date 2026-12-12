//go:build windows

package ntfshelper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modAdvapi32                  = windows.NewLazySystemDLL("advapi32.dll")
	procImpersonateNamedPipe     = modAdvapi32.NewProc("ImpersonateNamedPipeClient")
	procRevertToSelf             = modAdvapi32.NewProc("RevertToSelf")
	procSetThreadToken           = modAdvapi32.NewProc("SetThreadToken")
	modKernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procReadFile                 = modKernel32.NewProc("ReadFile")
	procWriteFile                = modKernel32.NewProc("WriteFile")
	procWaitNamedPipeW           = modKernel32.NewProc("WaitNamedPipeW")
)

// IsCurrentProcessElevated checks whether the running Windows process holds an elevated Administrator/SYSTEM token.
func IsCurrentProcessElevated() bool {
	tok := windows.GetCurrentProcessToken()
	return tok.IsElevated()
}

// IsHelperBinaryInstalled checks whether deziromenu-ntfs-helper.exe exists beside the current executable.
func IsHelperBinaryInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	cand := filepath.Join(filepath.Dir(exe), "deziromenu-ntfs-helper.exe")
	info, err := os.Stat(cand)
	return err == nil && !info.IsDir()
}

// winCallerSession holds a duplicated impersonation token of the connected Named Pipe client
// so directory enumerability checks execute strictly under the caller's real Windows identity (AC-SEC-03).
type winCallerSession struct {
	callerSID string
	token     windows.Token
	mu        sync.Mutex
	closed    bool
}

func (s *winCallerSession) CallerID() string { return s.callerSID }

// CanEnumerateDir impersonates the caller's real Windows token on a locked OS thread and verifies
// FILE_LIST_DIRECTORY access to dirPath WITHOUT following reparse points!
func (s *winCallerSession) CanEnumerateDir(dirPath string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.token == 0 {
		return false
	}

	p16, err := windows.UTF16PtrFromString(dirPath)
	if err != nil {
		return false
	}

	// Lock OS thread for the duration of SetThreadToken impersonation so no other goroutine ever runs impersonated!
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	r1, _, _ := procSetThreadToken.Call(0, uintptr(s.token))
	if r1 == 0 {
		return false
	}
	defer procRevertToSelf.Call()

	h, err := windows.CreateFile(
		p16,
		windows.FILE_LIST_DIRECTORY|windows.FILE_TRAVERSE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return false
	}
	var bhfi windows.ByHandleFileInformation
	gerr := windows.GetFileInformationByHandle(h, &bhfi)
	_ = windows.CloseHandle(h)
	if gerr != nil {
		return false
	}
	// Caller must be enumerating a real directory, not a reparse/junction masquerading as one.
	if bhfi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return false
	}
	if bhfi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	return true
}

func (s *winCallerSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.token != 0 {
		err := s.token.Close()
		s.token = 0
		return err
	}
	return nil
}

// HelperPipeSDDL builds the SDDL string for the NTFS helper Named Pipe:
// - Includes S:(ML;;NW;;;ME) (Medium Mandatory Integrity Label) so standard-user (Medium-integrity)
//   deziromenud.exe can connect cleanly to an elevated (High-integrity) helper without ERROR_ACCESS_DENIED,
//   while PIPE_REJECT_REMOTE_CLIENTS + ImpersonateNamedPipeClient still enforce per-caller ACLs (AC-SEC-03).
func HelperPipeSDDL(elevated bool, userSID string) string {
	if elevated {
		return "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)S:(ML;;NW;;;ME)"
	}
	return fmt.Sprintf("D:P(A;;GA;;;%s)S:(ML;;NW;;;ME)", userSID)
}

// buildHelperPipeSecurityAttributes constructs the Windows Named Pipe DACL + Medium Integrity SACL:
// - Always rejects remote clients (PIPE_REJECT_REMOTE_CLIENTS).
// - When elevated as service/admin: grants SYSTEM, Administrators, and Authenticated local users
//   read/write connect access with S:(ML;;NW;;;ME) Medium mandatory label so Medium-integrity
//   deziromenud.exe connects cleanly, while every request still enforces real caller-token ACL authorization (AC-SEC-03).
// - When running unprivileged (dev/self-test): restricts exclusively to current user's SID + S:(ML;;NW;;;ME).
func buildHelperPipeSecurityAttributes() (*windows.SecurityAttributes, error) {
	elevated := IsCurrentProcessElevated()
	userSID := ""
	if !elevated {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return nil, err
		}
		userSID = user.User.Sid.String()
	}
	sddl := HelperPipeSDDL(elevated, userSID)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}, nil
}

type helperPipeAddr string

func (a helperPipeAddr) Network() string { return "pipe" }
func (a helperPipeAddr) String() string  { return string(a) }

type helperPipeListener struct {
	addr          string
	sa            *windows.SecurityAttributes
	stopEv        windows.Handle
	acceptEv      windows.Handle
	acceptOl      windows.Overlapped // Heap-resident
	closed        atomic.Bool
	closeOnce     sync.Once
	mu            sync.Mutex
	acceptMu      sync.Mutex
	pendingHandle windows.Handle
}

// ListenHelperPipe opens the Windows Named Pipe for the minimal NTFS metadata helper.
func ListenHelperPipe(pipeName string) (net.Listener, error) {
	sa, err := buildHelperPipeSecurityAttributes()
	if err != nil {
		return nil, err
	}
	stopEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	acceptEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(stopEv)
		return nil, err
	}
	l := &helperPipeListener{
		addr:     pipeName,
		sa:       sa,
		stopEv:   stopEv,
		acceptEv: acceptEv,
	}
	h, err := l.createInstance(true)
	if err != nil {
		_ = windows.CloseHandle(acceptEv)
		_ = windows.CloseHandle(stopEv)
		return nil, err
	}
	l.pendingHandle = h
	return l, nil
}

func (l *helperPipeListener) createInstance(first bool) (windows.Handle, error) {
	p16, err := windows.UTF16PtrFromString(l.addr)
	if err != nil {
		return 0, err
	}
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	return windows.CreateNamedPipe(p16, openMode, pipeMode, windows.PIPE_UNLIMITED_INSTANCES, 64*1024, 64*1024, 0, l.sa)
}

func (l *helperPipeListener) Accept() (net.Conn, error) {
	l.acceptMu.Lock()
	defer l.acceptMu.Unlock()

	for {
		if l.closed.Load() {
			return nil, net.ErrClosed
		}
		l.mu.Lock()
		h := l.pendingHandle
		l.pendingHandle = 0
		l.mu.Unlock()

		var err error
		if h == 0 {
			h, err = l.createInstance(false)
			if err != nil {
				return nil, err
			}
		}

		_ = windows.ResetEvent(l.acceptEv)
		l.acceptOl = windows.Overlapped{HEvent: l.acceptEv}
		err = windows.ConnectNamedPipe(h, &l.acceptOl)
		connected := false
		switch {
		case err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED):
			connected = true
		case errors.Is(err, windows.ERROR_IO_PENDING):
			handles := []windows.Handle{l.acceptEv, l.stopEv}
			res, werr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if werr != nil || res == windows.WAIT_OBJECT_0+1 || l.closed.Load() {
				_ = windows.CancelIoEx(h, &l.acceptOl)
				var dummy uint32
				_ = windows.GetOverlappedResult(h, &l.acceptOl, &dummy, true)
				_ = windows.CloseHandle(h)
				return nil, net.ErrClosed
			}
			var transferred uint32
			if gerr := windows.GetOverlappedResult(h, &l.acceptOl, &transferred, true); gerr == nil {
				connected = true
			}
		}
		if !connected {
			_ = windows.CloseHandle(h)
			if l.closed.Load() {
				return nil, net.ErrClosed
			}
			continue
		}

		if !l.closed.Load() {
			if nextH, nerr := l.createInstance(false); nerr == nil {
				l.mu.Lock()
				if l.closed.Load() {
					_ = windows.CloseHandle(nextH)
				} else {
					l.pendingHandle = nextH
				}
				l.mu.Unlock()
			}
		}
		return newHelperPipeConn(h, l.addr)
	}
}

func (l *helperPipeListener) Close() error {
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		_ = windows.SetEvent(l.stopEv)
		l.mu.Lock()
		if l.pendingHandle != 0 {
			_ = windows.CloseHandle(l.pendingHandle)
			l.pendingHandle = 0
		}
		l.mu.Unlock()
		l.acceptMu.Lock()
		_ = windows.CloseHandle(l.acceptEv)
		_ = windows.CloseHandle(l.stopEv)
		l.acceptMu.Unlock()
	})
	return nil
}

func (l *helperPipeListener) Addr() net.Addr { return helperPipeAddr(l.addr) }

// DialHelperPipe connects from the ordinary-user engine to the NTFS helper pipe with SECURITY_IMPERSONATION
// so the helper can authorize requested roots under our real Windows token (Spec IDX-005).
func DialHelperPipe(ctx context.Context, pipeName string) (net.Conn, error) {
	p16, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(
			p16,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IMPERSONATION,
			0,
		)
		if err == nil {
			return newHelperPipeConn(h, pipeName)
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			r1, _, _ := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(p16)), 100)
			if r1 == 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
			continue
		}
		return nil, fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
}

type helperPipeConn struct {
	handle        windows.Handle
	addr          string
	stopEv        windows.Handle
	readEv        windows.Handle
	writeEv       windows.Handle
	readOl        windows.Overlapped
	writeOl       windows.Overlapped
	closed        atomic.Bool
	closeOnce     sync.Once
	readDeadline  atomic.Int64
	writeDeadline atomic.Int64
	readMu        sync.Mutex
	writeMu       sync.Mutex
}

func newHelperPipeConn(h windows.Handle, addr string) (*helperPipeConn, error) {
	stopEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	readEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(stopEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	writeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(readEv)
		_ = windows.CloseHandle(stopEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &helperPipeConn{
		handle:  h,
		addr:    addr,
		stopEv:  stopEv,
		readEv:  readEv,
		writeEv: writeEv,
	}, nil
}

// AuthenticateCaller extracts the connected client's real Windows security token via ImpersonateNamedPipeClient.
// Because Windows requires at least one byte read before ImpersonateNamedPipeClient succeeds on some versions
// if called before client writes, we capture the token after ensuring the connection is established or fallback
// cleanly to rejecting anonymous/unverified clients.
func (c *helperPipeConn) AuthenticateCaller() (CallerSession, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	r1, _, impErr := procImpersonateNamedPipe.Call(uintptr(c.handle))
	if r1 == 0 {
		// On Windows, ImpersonateNamedPipeClient may return ERROR_CANNOT_IMPERSONATE until the client sends
		// its first frame, or if client connected with SECURITY_IDENTIFICATION instead of SECURITY_IMPERSONATION.
		return nil, fmt.Errorf("%w: ImpersonateNamedPipeClient failed: %v", ErrCallerUnauthorized, impErr)
	}
	var threadTok windows.Token
	openErr := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE|windows.TOKEN_DUPLICATE, true, &threadTok)
	procRevertToSelf.Call()
	if openErr != nil {
		return nil, fmt.Errorf("%w: OpenThreadToken failed: %v", ErrCallerUnauthorized, openErr)
	}

	// Duplicate into a clean impersonation token owned by this CallerSession.
	var dupTok windows.Token
	dupErr := windows.DuplicateTokenEx(
		threadTok,
		windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE,
		nil,
		windows.SecurityImpersonation,
		windows.TokenImpersonation,
		&dupTok,
	)
	_ = threadTok.Close()
	if dupErr != nil {
		return nil, fmt.Errorf("%w: DuplicateTokenEx failed: %v", ErrCallerUnauthorized, dupErr)
	}

	user, uerr := dupTok.GetTokenUser()
	if uerr != nil {
		_ = dupTok.Close()
		return nil, fmt.Errorf("%w: GetTokenUser failed: %v", ErrCallerUnauthorized, uerr)
	}
	sidStr := user.User.Sid.String()
	// Reject anonymous logon SID (S-1-5-7).
	if sidStr == "S-1-5-7" {
		_ = dupTok.Close()
		return nil, fmt.Errorf("%w: anonymous callers are rejected", ErrCallerUnauthorized)
	}

	return &winCallerSession{
		callerSID: sidStr,
		token:     dupTok,
	}, nil
}

func (c *helperPipeConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.closed.Load() {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	_ = windows.ResetEvent(c.readEv)
	c.readOl = windows.Overlapped{HEvent: c.readEv}
	r1, _, err := procReadFile.Call(uintptr(c.handle), uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)), 0, uintptr(unsafe.Pointer(&c.readOl)))
	if r1 == 0 {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) || errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return 0, io.EOF
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return 0, err
		}
		timeout := deadlineToWinTimeout(c.readDeadline.Load())
		handles := []windows.Handle{c.readEv, c.stopEv}
		res, werr := windows.WaitForMultipleObjects(handles, false, timeout)
		if werr != nil || res == uint32(windows.WAIT_TIMEOUT) || res == windows.WAIT_OBJECT_0+1 || c.closed.Load() {
			_ = windows.CancelIoEx(c.handle, &c.readOl)
			var dummy uint32
			_ = windows.GetOverlappedResult(c.handle, &c.readOl, &dummy, true)
			if res == uint32(windows.WAIT_TIMEOUT) {
				return 0, pipeTimeoutErr{}
			}
			return 0, io.EOF
		}
	}
	var n uint32
	gerr := windows.GetOverlappedResult(c.handle, &c.readOl, &n, true)
	runtime.KeepAlive(p)
	runtime.KeepAlive(c)
	if gerr != nil {
		if errors.Is(gerr, windows.ERROR_BROKEN_PIPE) || errors.Is(gerr, windows.ERROR_HANDLE_EOF) {
			return 0, io.EOF
		}
		return 0, gerr
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n), nil
}

func (c *helperPipeConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	total := 0
	for total < len(p) {
		if c.closed.Load() {
			return total, net.ErrClosed
		}
		_ = windows.ResetEvent(c.writeEv)
		c.writeOl = windows.Overlapped{HEvent: c.writeEv}
		chunk := p[total:]
		r1, _, err := procWriteFile.Call(uintptr(c.handle), uintptr(unsafe.Pointer(&chunk[0])), uintptr(len(chunk)), 0, uintptr(unsafe.Pointer(&c.writeOl)))
		if r1 == 0 {
			if !errors.Is(err, windows.ERROR_IO_PENDING) {
				return total, err
			}
			timeout := deadlineToWinTimeout(c.writeDeadline.Load())
			handles := []windows.Handle{c.writeEv, c.stopEv}
			res, werr := windows.WaitForMultipleObjects(handles, false, timeout)
			if werr != nil || res == uint32(windows.WAIT_TIMEOUT) || res == windows.WAIT_OBJECT_0+1 || c.closed.Load() {
				_ = windows.CancelIoEx(c.handle, &c.writeOl)
				var dummy uint32
				_ = windows.GetOverlappedResult(c.handle, &c.writeOl, &dummy, true)
				if res == uint32(windows.WAIT_TIMEOUT) {
					return total, pipeTimeoutErr{}
				}
				return total, net.ErrClosed
			}
		}
		var n uint32
		gerr := windows.GetOverlappedResult(c.handle, &c.writeOl, &n, true)
		runtime.KeepAlive(chunk)
		runtime.KeepAlive(c)
		if gerr != nil {
			return total, gerr
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
		total += int(n)
	}
	return total, nil
}

func (c *helperPipeConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_ = windows.SetEvent(c.stopEv)
		_ = windows.CancelIoEx(c.handle, nil)
		c.readMu.Lock()
		c.writeMu.Lock()
		err = windows.CloseHandle(c.handle)
		c.handle = 0
		_ = windows.CloseHandle(c.readEv)
		c.readEv = 0
		_ = windows.CloseHandle(c.writeEv)
		c.writeEv = 0
		c.writeMu.Unlock()
		c.readMu.Unlock()
		_ = windows.CloseHandle(c.stopEv)
	})
	return err
}

func (c *helperPipeConn) LocalAddr() net.Addr                { return helperPipeAddr(c.addr) }
func (c *helperPipeConn) RemoteAddr() net.Addr               { return helperPipeAddr(c.addr) }
func (c *helperPipeConn) SetDeadline(t time.Time) error      { _ = c.SetReadDeadline(t); return c.SetWriteDeadline(t) }
func (c *helperPipeConn) SetReadDeadline(t time.Time) error  { c.readDeadline.Store(t.UnixNano()); return nil }
func (c *helperPipeConn) SetWriteDeadline(t time.Time) error { c.writeDeadline.Store(t.UnixNano()); return nil }

func deadlineToWinTimeout(unixNano int64) uint32 {
	if unixNano <= 0 {
		return windows.INFINITE
	}
	rem := time.Until(time.Unix(0, unixNano))
	if rem <= 0 {
		return 0
	}
	ms := rem.Milliseconds()
	if ms > 0x7fffffff {
		return 0x7fffffff
	}
	return uint32(ms)
}

type pipeTimeoutErr struct{}

func (pipeTimeoutErr) Error() string   { return "i/o timeout" }
func (pipeTimeoutErr) Timeout() bool   { return true }
func (pipeTimeoutErr) Temporary() bool { return true }
