package capfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDOSAliasGrantAndExclusions(t *testing.T) {
	d := filepath.Join(t.TempDir(), "Authorized workspace with a long name")
	private := filepath.Join(d, "Internal state must remain protected")
	if err := os.MkdirAll(private, 0700); err != nil {
		t.Fatal(err)
	}
	secret := file(t, filepath.Join(private, "data.txt"), "private")
	normal := file(t, filepath.Join(d, "hello.txt"), "OK")
	alias := func(name string) string {
		t.Helper()
		p, e := windows.UTF16PtrFromString(name)
		if e != nil {
			t.Fatal(e)
		}
		var b [32768]uint16
		n, e := windows.GetShortPathName(p, &b[0], uint32(len(b)))
		if e != nil || n == 0 || int(n) >= len(b) {
			t.Skip("DOS aliases unavailable")
		}
		return windows.UTF16ToString(b[:n])
	}
	s := alias(d)
	if strings.EqualFold(s, d) {
		t.Skip("8.3 creation disabled on this volume")
	}
	long, e := longPath(d)
	if e != nil {
		t.Fatal(e)
	}
	for _, root := range []string{s, long} {
		grant, e := Capture(root, nil)
		if e != nil {
			t.Fatalf("directory grant: %v", e)
		}
		text, _, e := grant.Read(t.Context(), filepath.Join(root, filepath.Base(normal)), 10, nil)
		if e != nil || text != "OK" {
			t.Fatal(text, e)
		}
		for _, ex := range []string{alias(private), filepath.Join(long, filepath.Base(private))} {
			target := filepath.Join(root, filepath.Base(private), filepath.Base(secret))
			if _, e = grant.Check(target, []string{ex}); e == nil {
				t.Fatal("accepted protected alias")
			}
			if _, e = Capture(target, []string{ex}); e == nil {
				t.Fatal("captured protected alias")
			}
		}
	}
}
