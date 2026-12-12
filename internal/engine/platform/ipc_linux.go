//go:build linux

package platform

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

type linuxUDSListener struct {
	net.Listener
	addr string
	uid  int
}

// ListenIPC creates a Linux Unix Domain Socket inside a 0700 user-private directory with 0600 socket mode
// and verifies SO_PEERCRED UID == current user on every accepted connection (Spec §13.1, PORT-005, AC-SEC-01).
func ListenIPC(addr string) (IPCListener, error) {
	dir := filepath.Dir(addr)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir socket dir %q: %w", dir, err)
	}
	dinfo, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if dinfo.Mode()&os.ModeSymlink != 0 || !dinfo.IsDir() {
		return nil, fmt.Errorf("socket parent %q must be a real private directory", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("chmod socket dir 0700: %w", err)
	}

	// Verify ownership of parent directory matches current UID.
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return nil, err
	}
	uid := os.Getuid()
	if int(st.Uid) != uid {
		return nil, fmt.Errorf("socket directory %q owned by uid %d (expected %d)", dir, st.Uid, uid)
	}

	// Remove stale socket only if no active daemon responds on it.
	if _, err := os.Lstat(addr); err == nil {
		conn, derr := net.DialTimeout("unix", addr, 200*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			return nil, ErrLockHeld
		}
		_ = os.Remove(addr)
	}

	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, fmt.Errorf("listen unix %q: %w", addr, err)
	}
	if err := os.Chmod(addr, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(addr)
		return nil, fmt.Errorf("chmod socket 0600: %w", err)
	}

	return &linuxUDSListener{
		Listener: ln,
		addr:     addr,
		uid:      uid,
	}, nil
}

func (l *linuxUDSListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		peerUID, err := verifyUnixPeerUID(c, l.uid)
		if err != nil {
			_ = c.Close()
			continue
		}
		return &linuxIPCConn{Conn: c, peerUID: peerUID, verified: true}, nil
	}
}

func (l *linuxUDSListener) Close() error {
	err := l.Listener.Close()
	_ = os.Remove(l.addr)
	return err
}

func (l *linuxUDSListener) IPCAddress() string { return l.addr }

func verifyUnixPeerUID(c net.Conn, expectedUID int) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return -1, ErrPeerUnauthorized
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *unix.Ucred
	var sockErr error
	if ctrlErr := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); ctrlErr != nil {
		return -1, ctrlErr
	}
	if sockErr != nil {
		return -1, sockErr
	}
	if int(cred.Uid) != expectedUID {
		return int(cred.Uid), ErrPeerUnauthorized
	}
	return int(cred.Uid), nil
}

// DialIPC connects to a local user-private Linux Unix Domain Socket and verifies peer UID matches current user.
func DialIPC(ctx context.Context, addr string) (IPCConn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", addr)
	if err != nil {
		return nil, err
	}
	uid := os.Getuid()
	peerUID, err := verifyUnixPeerUID(c, uid)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return &linuxIPCConn{Conn: c, peerUID: peerUID, verified: true}, nil
}

type linuxIPCConn struct {
	net.Conn
	peerUID  int
	verified bool
}

func (c *linuxIPCConn) PeerUID() int       { return c.peerUID }
func (c *linuxIPCConn) PeerVerified() bool { return c.verified }
