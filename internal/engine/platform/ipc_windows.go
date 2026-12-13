//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procWaitNamedPipeW = modKernel32.NewProc("WaitNamedPipeW")
	procReadFile       = modKernel32.NewProc("ReadFile")
	procWriteFile      = modKernel32.NewProc("WriteFile")
)

func waitNamedPipe(p16 *uint16, timeoutMS uint32) error {
	r1, _, err := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(p16)), uintptr(timeoutMS))
	if r1 == 0 {
		return err
	}
	return nil
}

// overlappedReadFile calls Win32 ReadFile with lpNumberOfBytesRead=NULL per MSDN overlapped I/O rules.
// ol MUST be heap-allocated (never on a movable Go stack).
func overlappedReadFile(h windows.Handle, p []byte, ol *windows.Overlapped) error {
	r1, _, err := procReadFile.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&p[0])),
		uintptr(len(p)),
		0, // MUST be NULL when lpOverlapped != NULL
		uintptr(unsafe.Pointer(ol)),
	)
	runtime.KeepAlive(p)
	runtime.KeepAlive(ol)
	if r1 != 0 {
		return nil
	}
	return err
}

// overlappedWriteFile calls Win32 WriteFile with lpNumberOfBytesWritten=NULL per MSDN overlapped I/O rules.
// ol MUST be heap-allocated (never on a movable Go stack).
func overlappedWriteFile(h windows.Handle, p []byte, ol *windows.Overlapped) error {
	r1, _, err := procWriteFile.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&p[0])),
		uintptr(len(p)),
		0, // MUST be NULL when lpOverlapped != NULL
		uintptr(unsafe.Pointer(ol)),
	)
	runtime.KeepAlive(p)
	runtime.KeepAlive(ol)
	if r1 != 0 {
		return nil
	}
	return err
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

// buildOwnerOnlySecurityAttributes creates a Win32 SECURITY_ATTRIBUTES whose DACL grants
// GENERIC_ALL exclusively to the current user's SID (Spec §13.1, AC-SEC-01).
func buildOwnerOnlySecurityAttributes() (*windows.SecurityAttributes, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("GetTokenUser: %w", err)
	}
	sidStr := user.User.Sid.String()
	// Protected DACL: ONLY the current user SID has access (no Everyone, no other local users).
	sddl := fmt.Sprintf("D:P(A;;GA;;;%s)", sidStr)
	if token.IsElevated() {
		// A medium-integrity launcher may connect to its own elevated session.
		sddl += "S:(ML;;NW;;;ME)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("SecurityDescriptorFromString: %w", err)
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}, nil
}

type winPipeListener struct {
	addr      string
	sa        *windows.SecurityAttributes
	stopEvent windows.Handle
	acceptEv  windows.Handle
	acceptOl  windows.Overlapped // Heap-resident; never moved by Go stack growth
	closed    atomic.Bool
	closeOnce sync.Once

	mu            sync.Mutex
	acceptMu      sync.Mutex
	pendingHandle windows.Handle
}

// ListenIPC creates a Windows Named Pipe listener restricted via owner-only DACL (Spec §13.1, AC-SEC-01).
func ListenIPC(addr string) (IPCListener, error) {
	sa, err := buildOwnerOnlySecurityAttributes()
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
	l := &winPipeListener{
		addr:      addr,
		sa:        sa,
		stopEvent: stopEv,
		acceptEv:  acceptEv,
	}
	// Pre-create first pipe instance immediately so clients can connect without racing Accept().
	h, err := l.createPipeInstance(true)
	if err != nil {
		_ = windows.CloseHandle(acceptEv)
		_ = windows.CloseHandle(stopEv)
		return nil, err
	}
	l.pendingHandle = h
	return l, nil
}

func (l *winPipeListener) createPipeInstance(first bool) (windows.Handle, error) {
	p16, err := windows.UTF16PtrFromString(l.addr)
	if err != nil {
		return 0, err
	}
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	h, err := windows.CreateNamedPipe(
		p16,
		openMode,
		pipeMode,
		windows.PIPE_UNLIMITED_INSTANCES,
		64*1024,
		64*1024,
		0,
		l.sa,
	)
	if err != nil {
		return 0, fmt.Errorf("CreateNamedPipe(%q): %w", l.addr, err)
	}
	return h, nil
}

func (l *winPipeListener) Accept() (net.Conn, error) {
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
			h, err = l.createPipeInstance(false)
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
			handles := []windows.Handle{l.acceptEv, l.stopEvent}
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

		// Pre-create next pipe instance so concurrent clients never hit ERROR_FILE_NOT_FOUND.
		if !l.closed.Load() {
			if nextH, nerr := l.createPipeInstance(false); nerr == nil {
				l.mu.Lock()
				if l.closed.Load() {
					_ = windows.CloseHandle(nextH)
				} else {
					l.pendingHandle = nextH
				}
				l.mu.Unlock()
			}
		}

		return newWinPipeConn(h, l.addr, true)
	}
}

func (l *winPipeListener) Close() error {
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		_ = windows.SetEvent(l.stopEvent)
		l.mu.Lock()
		if l.pendingHandle != 0 {
			_ = windows.CloseHandle(l.pendingHandle)
			l.pendingHandle = 0
		}
		l.mu.Unlock()
		// Wait for any in-flight Accept to exit before closing acceptEv/stopEvent.
		l.acceptMu.Lock()
		_ = windows.CloseHandle(l.acceptEv)
		_ = windows.CloseHandle(l.stopEvent)
		l.acceptMu.Unlock()
	})
	return nil
}

func (l *winPipeListener) Addr() net.Addr     { return pipeAddr(l.addr) }
func (l *winPipeListener) IPCAddress() string { return l.addr }

// DialIPC connects to a local user-private Windows Named Pipe with context cancellation.
func DialIPC(ctx context.Context, addr string) (IPCConn, error) {
	p16, err := windows.UTF16PtrFromString(addr)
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
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION,
			0,
		)
		if err == nil {
			return newWinPipeConn(h, addr, true)
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			if werr := waitNamedPipe(p16, 100); werr != nil {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
			continue
		}
		return nil, err
	}
}

// PipeServerPID verifies the owner of a pipe we just opened before sending
// settings or search terms to a managed service.
func PipeServerPID(conn IPCConn) (uint32, error) {
	c, ok := conn.(*winPipeConn)
	if !ok {
		return 0, net.ErrClosed
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	var pid uint32
	err := windows.GetNamedPipeServerProcessId(c.handle, &pid)
	return pid, err
}

type winPipeConn struct {
	handle        windows.Handle
	addr          string
	stopEvent     windows.Handle
	readEv        windows.Handle
	writeEv       windows.Handle
	readOl        windows.Overlapped // Heap-resident; never moved by Go stack growth
	writeOl       windows.Overlapped // Heap-resident; never moved by Go stack growth
	closed        atomic.Bool
	closeOnce     sync.Once
	verified      bool
	readDeadline  atomic.Int64
	writeDeadline atomic.Int64
	readMu        sync.Mutex
	writeMu       sync.Mutex
}

func newWinPipeConn(h windows.Handle, addr string, verified bool) (*winPipeConn, error) {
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
	return &winPipeConn{
		handle:    h,
		addr:      addr,
		stopEvent: stopEv,
		readEv:    readEv,
		writeEv:   writeEv,
		verified:  verified,
	}, nil
}

func (c *winPipeConn) Read(p []byte) (int, error) {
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

	err := overlappedReadFile(c.handle, p, &c.readOl)
	if err != nil {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) || errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return 0, io.EOF
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return 0, err
		}

		timeout := deadlineToWinTimeout(c.readDeadline.Load())
		handles := []windows.Handle{c.readEv, c.stopEvent}
		res, werr := windows.WaitForMultipleObjects(handles, false, timeout)
		if werr != nil {
			_ = windows.CancelIoEx(c.handle, &c.readOl)
			var dummy uint32
			_ = windows.GetOverlappedResult(c.handle, &c.readOl, &dummy, true)
			return 0, werr
		}
		if res == uint32(windows.WAIT_TIMEOUT) {
			_ = windows.CancelIoEx(c.handle, &c.readOl)
			var dummy uint32
			_ = windows.GetOverlappedResult(c.handle, &c.readOl, &dummy, true)
			return 0, osTimeoutError{}
		}
		if res == windows.WAIT_OBJECT_0+1 || c.closed.Load() {
			_ = windows.CancelIoEx(c.handle, &c.readOl)
			var dummy uint32
			_ = windows.GetOverlappedResult(c.handle, &c.readOl, &dummy, true)
			return 0, io.EOF
		}
	}

	var n uint32
	gerr := windows.GetOverlappedResult(c.handle, &c.readOl, &n, true)
	runtime.KeepAlive(p)
	runtime.KeepAlive(c)
	if gerr != nil {
		if errors.Is(gerr, windows.ERROR_BROKEN_PIPE) || errors.Is(gerr, windows.ERROR_HANDLE_EOF) || errors.Is(gerr, windows.ERROR_NO_DATA) {
			return 0, io.EOF
		}
		return 0, gerr
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n), nil
}

func (c *winPipeConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}

	total := 0
	for total < len(p) {
		if c.closed.Load() {
			return total, net.ErrClosed
		}
		_ = windows.ResetEvent(c.writeEv)
		c.writeOl = windows.Overlapped{HEvent: c.writeEv}

		chunk := p[total:]
		err := overlappedWriteFile(c.handle, chunk, &c.writeOl)
		if err != nil {
			if !errors.Is(err, windows.ERROR_IO_PENDING) {
				return total, err
			}
			timeout := deadlineToWinTimeout(c.writeDeadline.Load())
			handles := []windows.Handle{c.writeEv, c.stopEvent}
			res, werr := windows.WaitForMultipleObjects(handles, false, timeout)
			if werr != nil {
				_ = windows.CancelIoEx(c.handle, &c.writeOl)
				var dummy uint32
				_ = windows.GetOverlappedResult(c.handle, &c.writeOl, &dummy, true)
				return total, werr
			}
			if res == uint32(windows.WAIT_TIMEOUT) {
				_ = windows.CancelIoEx(c.handle, &c.writeOl)
				var dummy uint32
				_ = windows.GetOverlappedResult(c.handle, &c.writeOl, &dummy, true)
				return total, osTimeoutError{}
			}
			if res == windows.WAIT_OBJECT_0+1 || c.closed.Load() {
				_ = windows.CancelIoEx(c.handle, &c.writeOl)
				var dummy uint32
				_ = windows.GetOverlappedResult(c.handle, &c.writeOl, &dummy, true)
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

func (c *winPipeConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_ = windows.SetEvent(c.stopEvent)
		_ = windows.CancelIoEx(c.handle, nil)
		// Acquire both locks before closing handle and events so no in-flight Read/Write touches freed handles.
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
		_ = windows.CloseHandle(c.stopEvent)
	})
	return err
}

func (c *winPipeConn) LocalAddr() net.Addr  { return pipeAddr(c.addr) }
func (c *winPipeConn) RemoteAddr() net.Addr { return pipeAddr(c.addr) }
func (c *winPipeConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}
func (c *winPipeConn) SetReadDeadline(t time.Time) error {
	c.readDeadline.Store(t.UnixNano())
	return nil
}
func (c *winPipeConn) SetWriteDeadline(t time.Time) error {
	c.writeDeadline.Store(t.UnixNano())
	return nil
}
func (c *winPipeConn) PeerUID() int       { return -1 }
func (c *winPipeConn) PeerVerified() bool { return c.verified }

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

type osTimeoutError struct{}

func (osTimeoutError) Error() string   { return "i/o timeout" }
func (osTimeoutError) Timeout() bool   { return true }
func (osTimeoutError) Temporary() bool { return true }
