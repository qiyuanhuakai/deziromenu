package capfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func file(t *testing.T, p, data string) string {
	t.Helper()
	if e := os.WriteFile(p, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestAuthorizedObject(t *testing.T) {
	d := t.TempDir()
	path := file(t, filepath.Join(d, "汉字.txt"), "a中文z")
	protected := file(t, filepath.Join(d, "secret"), "x")
	dir, e := Capture(d, nil)
	if e != nil {
		t.Fatalf("dir %q %v", d, e)
	}
	scope, e := Capture(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !dir.Directory || scope.Directory {
		t.Fatal(dir, scope)
	}
	ctx := t.Context()
	for i, want := range []string{"a", "a", "a", "a中", "a中", "a中", "a中文", "a中文z"} {
		b, more, err := scope.Read(ctx, path, int64(i+1), nil)
		if err != nil || more != (i != 7) || b != want {
			t.Fatalf("%d %q %v %v", i, b, more, err)
		}
	}
	if _, _, e := scope.Read(ctx, protected, 20, nil); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	ex := []string{protected}
	if _, e := Capture(protected, ex); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	if _, e := dir.Check(protected, ex); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	list, more, e := dir.List(ctx, d, 5, ex)
	if e != nil || len(list) != 1 || list[0].Path != path || more {
		t.Fatal(list, more, e)
	}
	if _, e := dir.Check(file(t, filepath.Join(t.TempDir(), "outside"), "x"), nil); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	if _, _, e := dir.Read(ctx, path, 65537, nil); !errors.Is(e, command.ErrLimit) {
		t.Fatal(e)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, e := dir.Read(canceled, path, 10, nil); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e := os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	file(t, path, "other")
	if _, e := scope.Check(path, nil); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	if _, e := dir.Check(path, nil); e != nil {
		t.Fatal(e)
	}
}
func TestDeniedObjects(t *testing.T) {
	d := t.TempDir()
	scope, e := Capture(d, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e := scope.Read(t.Context(), file(t, filepath.Join(d, "bad"), "\xff"), 3, nil); !errors.Is(e, command.ErrUnsupported) {
		t.Fatal(e)
	}
	outside := file(t, filepath.Join(t.TempDir(), "sensitive"), "unknown")
	for _, tc := range []struct {
		name string
		link func(string, string) error
	}{{"soft", os.Symlink}, {"hard", os.Link}} {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Join(d, tc.name)
			if e := tc.link(outside, name); e != nil {
				t.Skip(e)
			}
			if _, e := Capture(name, nil); !errors.Is(e, denied) {
				t.Fatal(e)
			}
			if _, _, e := scope.Read(t.Context(), name, 1024, nil); !errors.Is(e, denied) {
				t.Fatal(e)
			}
		})
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{`C:`, `\\server\share\file`, `C:\a\b:stream`, `\\?\C:\bad`, `C:\bad.`} {
			if local(name) {
				t.Error(name)
			}
		}
	} else if _, e := Capture("/proc/self", nil); !errors.Is(e, denied) {
		t.Fatal(e)
	}
}
