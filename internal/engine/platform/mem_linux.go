//go:build linux

package platform

// TrimProcessWorkingSet is a clean no-op on Linux because Go's runtime.GC() +
// debug.FreeOSMemory() already return freed spans to the kernel via madvise(MADV_DONTNEED).
func TrimProcessWorkingSet() error {
	return nil
}
