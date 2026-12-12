package ntfshelper

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

type countingCaller struct {
	id          string
	allowedDirs map[string]bool
	calls       atomic.Int64
}

func (c *countingCaller) CallerID() string { return c.id }
func (c *countingCaller) CanEnumerateDir(dir string) bool {
	c.calls.Add(1)
	if c.allowedDirs == nil {
		return true
	}
	return c.allowedDirs[strings.ToLower(dir)]
}
func (c *countingCaller) Close() error { return nil }

// TestV014_BoundedFRNCacheMemoizesDirAuthAndInvalidatesOnSecurityChange proves that:
//  1. AuthorizeDirChain checks each unique directory FRN AT MOST ONCE across 1,000 file resolutions
//     (preventing hundreds of thousands of redundant CreateFileW disk opens during MFT enum).
//  2. A denied parent directory short-circuits without checking descendants.
//  3. InvalidateDirAuth / USNReasonSecurityChange immediately invalidates cached directory auth.
func TestV014_BoundedFRNCacheMemoizesDirAuthAndInvalidatesOnSecurityChange(t *testing.T) {
	cache := NewBoundedFRNCache(1024)
	const (
		rootFRN   uint64 = 5
		dirA      uint64 = 100
		dirB      uint64 = 200
		secretDir uint64 = 300
		secretSub uint64 = 301
	)
	cache.Put(DirNode{FRN: dirA, ParentFRN: rootFRN, Name: "Projects"})
	cache.Put(DirNode{FRN: dirB, ParentFRN: dirA, Name: "DeziroMenu"})
	cache.Put(DirNode{FRN: secretDir, ParentFRN: rootFRN, Name: "Private"})
	cache.Put(DirNode{FRN: secretSub, ParentFRN: secretDir, Name: "Nested"})

	caller := &countingCaller{
		id: "S-1-5-21-alice",
		allowedDirs: map[string]bool{
			`c:\`:                     true,
			`c:\projects`:             true,
			`c:\projects\deziromenu`:  true,
			`c:\private`:              false,
			`c:\private\nested`:       false,
		},
	}

	localAuth := map[uint64]bool{rootFRN: true}
	cache.SetDirAuth(caller.CallerID(), rootFRN, true)

	// Simulate 1,000 files under C:\Projects\DeziroMenu\ — only 2 unique non-root dirs (dirA, dirB)!
	for i := 0; i < 1000; i++ {
		_, dirs, frns, under, hitRep, _ := cache.ResolvePathWithFRNs(dirB, fmt.Sprintf("f_%04d.go", i), rootFRN, `C:\`)
		if !under || hitRep {
			t.Fatalf("expected file under root, got under=%v hitRep=%v", under, hitRep)
		}
		if !AuthorizeDirChain(caller, cache, dirs, frns, localAuth) {
			t.Fatalf("expected authorized chain for %v", dirs)
		}
	}
	if got := caller.calls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 CanEnumerateDir calls across 1,000 files (dirA + dirB memoized), got %d", got)
	}

	// Simulate 200 files under denied C:\Private\Nested\ — should check C:\Private ONCE and short-circuit!
	for i := 0; i < 200; i++ {
		_, dirs, frns, under, hitRep, _ := cache.ResolvePathWithFRNs(secretSub, fmt.Sprintf("s_%03d.txt", i), rootFRN, `C:\`)
		if !under || hitRep {
			t.Fatalf("expected secret file under root, got under=%v hitRep=%v", under, hitRep)
		}
		if AuthorizeDirChain(caller, cache, dirs, frns, localAuth) {
			t.Fatalf("expected denied chain for %v", dirs)
		}
	}
	if got := caller.calls.Load(); got != 3 {
		t.Fatalf("expected exactly 3 total CanEnumerateDir calls (short-circuited on denied dir), got %d", got)
	}

	// Simulate a second stream reusing BoundedFRNCache (fresh localAuth) -> ZERO new disk checks!
	freshLocal := map[uint64]bool{rootFRN: true}
	_, dirs, frns, _, _, _ := cache.ResolvePathWithFRNs(dirB, "another.go", rootFRN, `C:\`)
	if !AuthorizeDirChain(caller, cache, dirs, frns, freshLocal) {
		t.Fatalf("expected cached authorization hit on second stream")
	}
	if got := caller.calls.Load(); got != 3 {
		t.Fatalf("expected 0 extra CanEnumerateDir calls on second stream from BoundedFRNCache, got %d", got)
	}

	// Simulate ACL revocation via USNReasonSecurityChange on dirB -> cache invalidates dirB!
	caller.allowedDirs[`c:\projects\deziromenu`] = false
	cache.InvalidateDirAuth(dirB)
	freshLocal2 := map[uint64]bool{rootFRN: true}
	if AuthorizeDirChain(caller, cache, dirs, frns, freshLocal2) {
		t.Fatalf("expected denied after InvalidateDirAuth(dirB)")
	}
	if got := caller.calls.Load(); got != 4 {
		t.Fatalf("expected 1 re-check after InvalidateDirAuth(dirB), got %d", got)
	}
}
