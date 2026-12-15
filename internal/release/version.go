// Package release defines the only versions the distribution system accepts.
// Do not use the more permissive CLI SemVer parser to authorize an installer.
package release

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var pattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-(alpha|beta|rc)\.([1-9][0-9]*))?$`)

type Version struct {
	Canonical string
	Preview   bool
	Numeric   [4]uint16
}

func Parse(s string) (Version, error) {
	m := pattern.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("invalid release version %q", s)
	}
	v := Version{Canonical: s, Preview: m[4] != ""}
	for i := range 3 {
		n, err := strconv.ParseUint(m[i+1], 10, 16)
		if err != nil {
			return Version{}, fmt.Errorf("version exceeds PE bounds: %q", s)
		}
		v.Numeric[i] = uint16(n)
	}
	v.Numeric[3] = 65535
	if v.Preview {
		n, err := strconv.ParseUint(m[5], 10, 16)
		if err != nil || n > 20000 {
			return Version{}, fmt.Errorf("preview serial out of range: %q", s)
		}
		v.Numeric[3] = map[string]uint16{"alpha": 0, "beta": 20000, "rc": 40000}[m[4]] + uint16(n)
	}
	return v, nil
}
func (v Version) PE() string {
	q := v.Numeric
	return fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])
}
func (v Version) Linux() string { return strings.Replace(v.Canonical, "-", "~", 1) }
func (v Version) Arch() string {
	base, pre, ok := strings.Cut(v.Canonical, "-")
	if !ok {
		return base
	}
	return base + strings.Replace(pre, ".", "", 1)
}
