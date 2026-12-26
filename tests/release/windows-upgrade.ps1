# Install only on disposable GitHub-hosted build machines, never the developer's desktop.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'Disposable Windows runner required' }
$before = (Get-Content -LiteralPath tests/release/previous -Raw).Trim()
$version = go run ./scripts/version.go
if ($LASTEXITCODE -or !$version) { throw 'Version unavailable' }
$numeric = go run ./scripts/version.go -format pe
if ($LASTEXITCODE -or !$numeric) { throw 'PE version unavailable' }
function Get-VerifiedMenuInstaller([string]$Release) {
    $old = Join-Path $env:RUNNER_TEMP "previous-$Release"
    New-Item -ItemType Directory -Path $old | Out-Null
    $filename = "deziromenu-$Release-windows-amd64-setup.exe"
    gh release download "v$Release" --repo qiyuanhuakai/deziromenu --dir $old --pattern $filename --pattern 'SHA256SUMS.txt' --pattern '*.sigstore.json' | Out-Host
    if ($LASTEXITCODE) { throw "Release $Release unavailable" }
    $env:DEZIROMENU_VERIFY_DIR = $old
    $env:DEZIROMENU_VERIFY_VERSION = $Release
    $env:DEZIROMENU_VERIFY_SUBSET = '1'
    go test -count=1 -v ./internal/updater -run '^TestAttestedRelease$' | Out-Host
    if ($LASTEXITCODE) { throw "Verification failed for $Release" }
    return Join-Path $old $filename
}

function Test-MenuProfile([string]$Operation) {
    python -X utf8 "$PSScriptRoot\profile.py" $Operation $portable
    if ($LASTEXITCODE) { throw "Legacy profile $Operation failed" }
}

function Get-MenuProcessNames {
    Get-Process -Name deziromenu,deziromenud,deziromenuctl,deziromenu-worker,seekfs -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -and (Split-Path -Parent $_.Path) -eq $target } |
        ForEach-Object { "$($_.Name) pid $($_.Id)" }
}

function Uninstall-MenuTestPackage {
    $uninstall = Start-Process -WindowStyle Hidden -FilePath "$target\Uninstall.exe" -ArgumentList "/S _?=$target" -PassThru
    if (!$uninstall.WaitForExit(60000) -or $uninstall.ExitCode) { throw "Silent uninstall failed code $($uninstall.ExitCode), processes $(Get-MenuProcessNames)" }
    foreach ($file in 'deziromenu-worker.exe','docs\plugin-sdk\README.md','deziromenud.exe','seekfs.exe','deziromenu.exe','deziromenuctl.exe') {
        if (Test-Path -LiteralPath "$target\$file") { throw "Installed file still present $file, processes $(Get-MenuProcessNames)" }
    }
    if (Get-MenuProcessNames) { throw 'Uninstall left processes running' }
    Test-MenuProfile verify
}

function Install-MenuTestPackage([string]$Path,[string]$ExpectedVersion) {
    $process = Start-Process -WindowStyle Hidden -FilePath $Path -ArgumentList "/S /D=$target" -PassThru
    if (!$process.WaitForExit(60000) -or $process.ExitCode -ne 0) { throw "Installer failed for $ExpectedVersion code $($process.ExitCode), processes $(Get-MenuProcessNames)" }
    if ((Get-Item "$target\deziromenu.exe").VersionInfo.ProductVersion -cne $ExpectedVersion) { throw 'Installed product version mismatch' }
    $v = (& "$target\deziromenuctl.exe" --version --json | ConvertFrom-Json)
    if ($LASTEXITCODE -or $v.app_version -cne $ExpectedVersion) { throw "CLI mismatch $($v | ConvertTo-Json)" }
}

$setup = Get-Item "dist\deziromenu-$version-windows-amd64-setup.exe"
if ($setup.VersionInfo.FileVersion -ne $numeric -or $setup.VersionInfo.ProductVersion -cne $version) { throw 'NSIS metadata mismatch' }
$previousSetup = Get-VerifiedMenuInstaller $before
$stable = '0.1.10'
if ($before -ne $stable) {
    $target = Join-Path $env:RUNNER_TEMP 'StableUpgrade'
    $portable = Join-Path $env:RUNNER_TEMP 'StableData'
    $oldStable = Get-VerifiedMenuInstaller $stable
    Install-MenuTestPackage $oldStable $stable
    Test-MenuProfile seed
    Install-MenuTestPackage $setup.FullName $version
    Test-MenuProfile verify
    $reply = & "$target\deziromenuctl.exe" --portable $portable --start-menu commands invoke core.version --json | ConvertFrom-Json
    if ($LASTEXITCODE -or $reply.outcome.text -cne "DeziroMenu v$version") { throw 'Stable upgrade IPC failed' }
    Uninstall-MenuTestPackage
    Write-Host "Direct upgrade $stable -> $version and removal passed"
}

$target = Join-Path $env:RUNNER_TEMP 'MenuUpgrade'
$portable = Join-Path $env:RUNNER_TEMP 'MenuData'
Install-MenuTestPackage $previousSetup $before
Test-MenuProfile seed
$oldMenu = & "$target\deziromenuctl.exe" --portable $portable --start-menu commands list --json | ConvertFrom-Json
if ($LASTEXITCODE -or $oldMenu.commands.id -notcontains 'core.version') { throw 'Previous menu unavailable' }
Install-MenuTestPackage $setup.FullName $version
foreach ($image in 'deziromenu','deziromenud','deziromenuctl','deziromenu-worker') {
    $info = (Get-Item "$target\$image.exe").VersionInfo
    if ($info.FileVersion -ne $numeric -or $info.ProductVersion -cne $version) { throw "Installed $image metadata mismatch" }
}
$ctl = "$target\deziromenuctl.exe"
foreach ($file in (Get-Content -LiteralPath 'packaging\guides.list')) {
    if (!(Test-Path -LiteralPath "$target\docs\$file" -PathType Leaf)) { throw "Guide missing from installer $file" }
}
foreach ($sample in 'calculator','local-text','greetings','projects','text-preview','git-version','batch-rename','text-tools','date-time','path-convert','lines','copy-names','markdown-link','colors','image-copy','project-tools') {
    $reply = & $ctl --portable $portable plugins validate "$target\docs\plugin-sdk\examples\$sample" --json | ConvertFrom-Json
    if ($LASTEXITCODE -or !$reply.valid -or $reply.id -cne "example.$sample") { throw "Installed SDK example invalid $sample" }
}
$list = & $ctl --portable $portable --start-menu commands list --json | ConvertFrom-Json
if ($LASTEXITCODE -or $list.commands.id -notcontains 'core.version') { throw 'Background menu unavailable' }
$reply = & $ctl --portable $portable commands invoke core.version --json | ConvertFrom-Json
if ($LASTEXITCODE -or $reply.outcome.text -cne "DeziroMenu v$version") { throw 'IPC command failed' }
if (Get-Process -Name deziromenu-worker -ErrorAction SilentlyContinue) { throw 'Unexpected persistent worker' }
Test-MenuProfile verify
# Refuse a downgrade before sending a quit signal to the active instance.
$rollback = Start-Process -WindowStyle Hidden -FilePath $previousSetup -ArgumentList "/S /D=$target" -PassThru
if (!$rollback.WaitForExit(60000) -or $rollback.ExitCode -ne 2) { throw "Downgrade was not blocked, code $($rollback.ExitCode)" }
$reply = & $ctl --portable $portable commands invoke core.version --json | ConvertFrom-Json
if ($LASTEXITCODE -or $reply.outcome.text -cne "DeziroMenu v$version") { throw 'Declined downgrade stopped the current menu' }
Test-MenuProfile verify
& "$PSScriptRoot\windows-selector.ps1" -InstallRoot $target
# Exercise replacement while a menu and a long-lived CLI hold their images.
$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = $ctl
$start.UseShellExecute = $false
$start.CreateNoWindow = $true
$start.RedirectStandardInput = $true
$start.RedirectStandardOutput = $true
$start.RedirectStandardError = $true
$start.StandardInputEncoding = [Text.UTF8Encoding]::new($false)
foreach ($arg in '--portable',$portable,'mcp') { $start.ArgumentList.Add($arg) }
$stdio = [Diagnostics.Process]::Start($start)
try {
    $stdio.StandardInput.WriteLine('{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}')
    $stdio.StandardInput.Flush()
    $hello = $stdio.StandardOutput.ReadLineAsync()
    if (!$hello.Wait(10000) -or ($hello.Result | ConvertFrom-Json).result.serverInfo.version -cne $version) { throw 'MCP hello failed' }
    Install-MenuTestPackage $setup.FullName $version
    if (!$stdio.WaitForExit(4000) -or $stdio.ExitCode -eq 0) { throw 'Old MCP process survived replacement' }
} finally {
    if (!$stdio.HasExited) { $stdio.Kill($true) }
    $stdio.Dispose()
}
Test-MenuProfile verify
# A locked image must fail the upgrade before it replaces the other
# binaries or deletes any settings. Hold a read-only handle like a scanner.
$busy = [IO.File]::OpenRead("$target\deziromenu-worker.exe")
try {
    $oldTime = (Get-Item -LiteralPath "$target\deziromenu.exe").LastWriteTimeUtc
    $attempt = Start-Process -WindowStyle Hidden -FilePath $setup.FullName -ArgumentList "/S /D=$target" -PassThru
    if (!$attempt.WaitForExit(60000) -or $attempt.ExitCode -ne 3) { throw "Busy installation was not refused $($attempt.ExitCode)" }
    if ((Get-Item -LiteralPath "$target\deziromenu.exe").LastWriteTimeUtc -ne $oldTime) { throw 'Launcher replaced during blocked update' }
} finally {
    $busy.Dispose()
}
Test-MenuProfile verify
Uninstall-MenuTestPackage
Write-Host "Verified $before -> $version, downgrade refusal, reinstallation, menu IPC and removal"
