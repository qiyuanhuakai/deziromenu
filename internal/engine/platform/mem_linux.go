//go:build linux

package platform

import "runtime/debug"

// Go heap scavenging is independent of the read-only shard mappings.
func TrimProcessWorkingSet() error {
	debug.FreeOSMemory()
	return nil
}
