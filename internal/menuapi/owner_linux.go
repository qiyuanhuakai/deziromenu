package menuapi

import "github.com/qiyuanhuakai/deziromenu/internal/engine/platform"

// DialIPC verifies the kernel-supplied SO_PEERCRED before returning.
func ownedServer(c platform.IPCConn) bool { return c.PeerVerified() }
