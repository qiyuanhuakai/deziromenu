package windows

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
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
$box=New-Object Windows.Forms.TextBox
$form.Controls.Add($box)
$form.Add_Shown({
 [Windows.Forms.Clipboard]::SetText('Deziro snippet probe')
 $form.Activate()
 $null=$box.Focus()
})
$box.Add_TextChanged({
 if($box.Text -eq 'Deziro snippet probe'){
  [IO.File]::WriteAllText($env:DEZIRO_RECEIVED,'ok')
  $form.Close()
 }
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
			if !paste(ctx) {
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
	t.Skip("no interactive foreground control on this hosted runner")
}
