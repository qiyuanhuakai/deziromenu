//go:build windows

package windows

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

func TestInteractiveExecutablePrompt(t *testing.T) {
	ref := &model.ExecutableRef{
		Path: `C:\Program Files\Test GUI.exe`,
		Args: []string{`"quoted" first`, "", `trailing space \`, `a&b%PATH%`, "中文"},
		CWD:  `C:\Folder with space`,
	}
	// os/exec wraps the system error on GUI launches; CreateProcess for
	// terminal apps returns the same code directly.
	wrapped := &os.PathError{Op: "fork/exec", Path: ref.Path, Err: windows.ERROR_ELEVATION_REQUIRED}
	calls := 0
	var result error
	prompt := func(_ windows.Handle, verb, file, args, dir *uint16, show int32) error {
		calls++
		if windows.UTF16PtrToString(verb) != "runas" || windows.UTF16PtrToString(file) != ref.Path || windows.UTF16PtrToString(dir) != ref.CWD || show != windows.SW_SHOWNORMAL {
			t.Fatal("wrong executable, consent verb, directory or show flag")
		}
		argv, err := windows.DecomposeCommandLine("test.exe " + windows.UTF16PtrToString(args))
		if err != nil || len(argv) == 0 || !slices.Equal(argv[1:], ref.Args) {
			t.Fatalf("argv changed: %q %v", argv, err)
		}
		return result
	}
	for _, err := range []error{wrapped, windows.ERROR_ELEVATION_REQUIRED} {
		if e := finishExecutableLaunch(t.Context(), ref, err, prompt); e != nil {
			t.Fatal(e)
		}
	}
	result = windows.ERROR_CANCELLED
	err := finishExecutableLaunch(t.Context(), ref, wrapped, prompt)
	var ae *model.AppError
	if !errors.As(err, &ae) || ae.Code != model.ErrCancelled {
		t.Fatalf("consent rejection: %v", err)
	}
	result = windows.ERROR_ELEVATION_REQUIRED
	err = finishExecutableLaunch(t.Context(), ref, wrapped, prompt)
	if !errors.As(err, &ae) || ae.Code != model.ErrLaunchFailed || strings.Contains(ae.Message, "fork/exec") || strings.Contains(ae.Message, ref.Path) {
		t.Fatalf("unexpected launch failure: %v", err)
	}
	if calls != 4 {
		t.Fatalf("wanted exactly one consent per attempt, got %d", calls)
	}
}

func TestExecutablePromptIsRestricted(t *testing.T) {
	noPrompt := func(_ windows.Handle, _, _, _, _ *uint16, _ int32) error {
		t.Fatal("unexpected elevation request")
		return nil
	}
	ctx := t.Context()
	ref := &model.ExecutableRef{Path: `C:\Program Files\test.exe`}
	if err := finishExecutableLaunch(ctx, ref, nil, noPrompt); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{windows.ERROR_ACCESS_DENIED, windows.ERROR_FILE_NOT_FOUND, windows.ERROR_BAD_EXE_FORMAT} {
		if e := finishExecutableLaunch(ctx, ref, err, noPrompt); e == nil {
			t.Fatal("suppressed launch failure")
		}
	}
	if err := finishExecutableLaunch(ctx, ref, windows.ERROR_ELEVATION_REQUIRED, nil); err == nil {
		t.Fatal("non-interactive error lost")
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if err := finishExecutableLaunch(done, ref, windows.ERROR_ELEVATION_REQUIRED, noPrompt); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, r := range []*model.ExecutableRef{
		{Path: "relative.exe"}, {Path: `C:\example.cmd`}, {Path: `C:\example.lnk`}, {Path: ref.Path, Args: []string{"a\x00b"}}, {Path: ref.Path, CWD: "a\x00b"},
	} {
		if err := finishExecutableLaunch(ctx, r, windows.ERROR_ELEVATION_REQUIRED, noPrompt); err == nil {
			t.Fatal("unsafe launch accepted")
		}
	}
}
