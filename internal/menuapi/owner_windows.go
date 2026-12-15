package menuapi

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"golang.org/x/sys/windows"
)

// Check the server's account as well as the pipe ACL before sending any arguments.
func ownedServer(c platform.IPCConn) bool {
	pid, err := platform.PipeServerPID(c)
	if err != nil {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	peer, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	us, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && peer.User.Sid.Equals(us.User.Sid)
}
