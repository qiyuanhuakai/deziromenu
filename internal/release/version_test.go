package release

import "testing"

func TestVersion(t *testing.T) {
	last := uint16(0)
	for _, s := range []string{"0.2.0-alpha.1", "0.2.0-alpha.2", "0.2.0-alpha.10", "0.2.0-beta.1", "0.2.0-rc.1", "0.2.0"} {
		v, err := Parse(s)
		if err != nil || v.Numeric[3] <= last {
			t.Fatal(s, v, err)
		}
		last = v.Numeric[3]
	}
	v, _ := Parse("0.2.0-rc.9")
	if v.PE() != "0.2.0.40009" || v.Linux() != "0.2.0~rc.9" || v.Arch() != "0.2.0rc9" {
		t.Fatal(v)
	}
	for _, s := range []string{"v0.2.0", "00.2.0", "0.2.00", "0.2.0-rc.01", "0.2.0-rc.0", "0.2.0-alpha.20001", "0.2.0-beta", "0.2.0-dev.1", "0.2.0-rc.1+foo", "0.2.0\n", "0.2", "0.2.99999"} {
		if _, err := Parse(s); err == nil {
			t.Fatal("accepted", s)
		}
	}
}
