package windows

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
)

// The receiving edit control and clipboard belong to a disposable hosted
// session. Never exercise the user's desktop, including during a local -race run.
func TestHostedWin32Paste(t *testing.T) {
	if os.Getenv("DEZIROMENU_NATIVE_PASTE_TEST") != "1" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Getenv("RUNNER_OS") != "Windows" {
		t.Skip("Windows hosted runner only")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	marker := filepath.Join(t.TempDir(), "accepted.txt")
	const form = `
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Windows.Forms
$form=New-Object Windows.Forms.Form
$form.TopMost=$true
# A Forms TextBox has a registered WindowsForms10.EDIT.* class name.
# Test the native EDIT allowlist rather than widening it to arbitrary names.
Add-Type -TypeDefinition @'
using System;
using System.Text;
using System.Runtime.InteropServices;
public class NativeEditReceiver {
 [DllImport("user32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
 static extern IntPtr CreateWindowExW(int ex,string name,string title,int flags,int x,int y,int w,int h,IntPtr parent,IntPtr menu,IntPtr instance,IntPtr param);
 [DllImport("user32.dll")] public static extern IntPtr SetFocus(IntPtr target);
 [DllImport("user32.dll", CharSet=CharSet.Unicode)]
 static extern int GetWindowTextW(IntPtr target,StringBuilder text,int length);
 public static IntPtr Create(IntPtr parent) {
  return CreateWindowExW(0,"EDIT","",0x50010080,12,12,222,30,parent,IntPtr.Zero,IntPtr.Zero,IntPtr.Zero);
 }
 public static string Text(IntPtr target) {
  var buf=new StringBuilder(128);
  GetWindowTextW(target,buf,buf.Capacity);
  return buf.ToString();
 }
}
'@
$box=[NativeEditReceiver]::Create($form.Handle)
if($box -eq [IntPtr]::Zero){throw 'Native receiver creation failed'}
$timer=New-Object Windows.Forms.Timer
$timer.Interval=60
$timer.Add_Tick({
 if([NativeEditReceiver]::Text($box) -eq 'Deziro snippet probe'){
  $timer.Stop()
  [IO.File]::WriteAllText($env:DEZIRO_RECEIVED,'ok')
  $form.Close()
 }
})
$form.Add_Shown({
 [Windows.Forms.Clipboard]::SetText('Deziro snippet probe')
 $form.Activate()
 $null=[NativeEditReceiver]::SetFocus($box)
 [IO.File]::WriteAllText($env:DEZIRO_RECEIVED+'.ready','ok')
 $timer.Start()
})
[void]$form.ShowDialog()
`
	receiver := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-STA", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", form)
	receiver.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	receiver.Env = append(os.Environ(), "DEZIRO_RECEIVED="+marker)
	if err := receiver.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = receiver.Wait() }()
	until := time.Now().Add(9 * time.Second)
	for time.Now().Before(until) {
		original := currentEdit()
		if original.pid == uint32(receiver.Process.Pid) {
			paste := (&Port{}).CapturePasteTarget()
			if paste == nil || currentEdit() != original {
				continue
			}
			if !paste(ctx, nil) {
				t.Fatal("unchanged edit control rejected")
			}
			for range 60 {
				if data, e := os.ReadFile(marker); e == nil && string(data) == "ok" {
					t.Log("verified WM_PASTE in separate Win32 edit control")
					return
				}
				time.Sleep(30 * time.Millisecond)
			}
			t.Fatal("receiver did not accept the expected text")
		}
		time.Sleep(70 * time.Millisecond)
	}
	if _, err := os.Stat(marker + ".ready"); err != nil {
		t.Fatal("hosted native EDIT receiver failed to initialize")
	}
	t.Skip("no interactive foreground control on this hosted runner")
}

func TestPasteInsertionPoint(t *testing.T) {
	caret := &desktop.PasteCaret{Before: "🙂中\n", After: "a\r\nb"}
	collapsed := func(n uint32) uint32 { return n<<16 | n }
	for _, tc := range []struct {
		rich  bool
		end   uint32
		want  uintptr
		valid bool
	}{
		{false, collapsed(19), 15, true},
		{true, collapsed(17), 14, true},
		{false, collapsed(18), 0, false},
		{false, 0xffffffff, 0, false},
		{true, 16<<16 | 17, 0, false},
	} {
		pos, ok := pasteInsertionPoint(tc.rich, caret, 10, tc.end)
		if ok != tc.valid || ok && pos != tc.want {
			t.Errorf("%+v got %d,%v", tc, pos, ok)
		}
	}
}
