# Only target the selector child spawned in our disposable hosted session.
param([Parameter(Mandatory)][string]$InstallRoot)
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'Disposable Windows runner required' }
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class MenuSelectorTest {
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll", CharSet=CharSet.Unicode, ExactSpelling=true)] static extern IntPtr FindWindowExW(IntPtr parent, IntPtr after, string name, string title);
    [DllImport("user32.dll")] static extern bool PostMessageW(IntPtr h, uint msg, UIntPtr key, IntPtr data);
    public static void Press(IntPtr h, int expected, int key) {
        uint pid;
        if (GetWindowThreadProcessId(h, out pid) == 0 || pid != expected) throw new Exception("Selector changed");
        // The outer window owns the title. MyGo dispatches input only from
        // its visible native surface, which must still belong to this child.
        h = FindWindowExW(h, IntPtr.Zero, "MyGoSurface", null);
        if (h == IntPtr.Zero || GetWindowThreadProcessId(h, out pid) == 0 || pid != expected) throw new Exception("Selector input surface missing");
        if (!PostMessageW(h, 0x100, (UIntPtr)key, (IntPtr)1) ||
            !PostMessageW(h, 0x101, (UIntPtr)key, (IntPtr)unchecked((int)0xc0000001))) throw new Exception("Cannot deliver key");
    }
}
'@

function Test-InstalledSelector([string]$Initial, [int[]]$Keys, [int]$ExpectedIndex) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = Join-Path $InstallRoot 'deziromenuctl.exe'
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $start.StandardInputEncoding = [Text.UTF8Encoding]::new($false)
    $start.StandardOutputEncoding = [Text.UTF8Encoding]::new($false)
    foreach ($arg in 'select','--json','--prompt','选择项目','--query',$Initial) { $start.ArgumentList.Add($arg) }
    $cli = [Diagnostics.Process]::Start($start)
    try {
        $cli.StandardInput.Write("first`r`n`r`n中文`r`n中文`r`n")
        $cli.StandardInput.Close()
        $deadline = (Get-Date).AddSeconds(15)
        $window = $null
        do {
            if ($cli.HasExited) { throw "Selector exited before opening $($cli.ExitCode) $($cli.StandardError.ReadToEnd())" }
            $child = Get-CimInstance -ClassName Win32_Process -Filter "ParentProcessId = $($cli.Id) AND Name = 'deziromenu.exe'" | Where-Object { $_.ExecutablePath -eq (Join-Path $InstallRoot 'deziromenu.exe') -and $_.CommandLine -like '*--selector-child' } | Select-Object -First 1
            if ($child) {
                $window = Get-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
                if ($window -and $window.MainWindowHandle -ne [IntPtr]::Zero -and $window.MainWindowTitle -eq 'DeziroMenu Select') { break }
            }
            Start-Sleep -Milliseconds 100
        } while ((Get-Date) -lt $deadline)
        if (!$window -or $window.MainWindowHandle -eq [IntPtr]::Zero -or $window.MainWindowTitle -ne 'DeziroMenu Select') { throw 'No private selector window' }
        Start-Sleep -Milliseconds 500
        foreach ($key in $Keys) {
            [MenuSelectorTest]::Press($window.MainWindowHandle, $window.Id, $key)
            Start-Sleep -Milliseconds 90
        }
        if (!$cli.WaitForExit(10000)) { throw "Selector did not exit for row $ExpectedIndex" }
        $result = $cli.StandardOutput.ReadToEnd()
        if ($ExpectedIndex -lt 0) {
            if ($cli.ExitCode -ne 1 -or $result) { throw 'Cancellation failed' }
        } else {
            $selected = $result | ConvertFrom-Json
            $text = if ($ExpectedIndex -eq 1) { '' } else { '中文' }
            if ($cli.ExitCode -ne 0 -or $selected.index -ne $ExpectedIndex -or $selected.text -cne $text) { throw "Selection mismatch $result" }
        }
    } finally {
        if (!$cli.HasExited) { $cli.Kill($true) }
        $cli.Dispose()
    }
}
Test-InstalledSelector '中文' @(40,13) 3
Test-InstalledSelector '' @(40,13) 1
Test-InstalledSelector '' @(27) -1
Write-Host 'Installed Windows selector passed with main menu running'
