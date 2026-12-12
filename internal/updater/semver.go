package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// Semver represents a parsed major.minor.patch[-prerelease] version.
type Semver struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease string
}

// ParseSemver parses a version string like "v0.1.0" or "0.1.0-beta.2".
func ParseSemver(raw string) (Semver, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx] // Ignore build metadata per SemVer 2.0.0.
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return Semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return Semver{}, fmt.Errorf("invalid semver major %q", raw)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return Semver{}, fmt.Errorf("invalid semver minor %q", raw)
	}
	patch := 0
	if len(parts) == 3 {
		patch, err = strconv.Atoi(parts[2])
		if err != nil || patch < 0 {
			return Semver{}, fmt.Errorf("invalid semver patch %q", raw)
		}
	}
	return Semver{Major: major, Minor: minor, Patch: patch, PreRelease: pre}, nil
}

// CompareSemver compares two semver strings: returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareSemver(a, b string) (int, error) {
	va, err := ParseSemver(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseSemver(b)
	if err != nil {
		return 0, err
	}
	if va.Major != vb.Major {
		return cmpInt(va.Major, vb.Major), nil
	}
	if va.Minor != vb.Minor {
		return cmpInt(va.Minor, vb.Minor), nil
	}
	if va.Patch != vb.Patch {
		return cmpInt(va.Patch, vb.Patch), nil
	}
	// Release > PreRelease per SemVer 2.0.0.
	if va.PreRelease == "" && vb.PreRelease == "" {
		return 0, nil
	}
	if va.PreRelease == "" {
		return 1, nil
	}
	if vb.PreRelease == "" {
		return -1, nil
	}
	return comparePreRelease(va.PreRelease, vb.PreRelease), nil
}

func comparePreRelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) < n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, erra := strconv.Atoi(pa[i])
		nb, errb := strconv.Atoi(pb[i])
		if erra == nil && errb == nil {
			return cmpInt(na, nb)
		}
		if erra == nil {
			return -1 // Numeric identifiers always have lower precedence than non-numeric.
		}
		if errb == nil {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
		return 1
	}
	return cmpInt(len(pa), len(pb))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
