# Install only on disposable GitHub-hosted build machines, never the developer's desktop.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'Disposable Windows runner required' }
$before = (Get-Content -LiteralPath tests/release/previous -Raw).Trim()
$version = go run ./scripts/version.go
if ($LASTEXITCODE -or !$version) { throw 'Version unavailable' }
$numeric = go run ./scripts/version.go -format pe
if ($LASTEXITCODE -or !$numeric) { throw 'PE version unavailable' }
$old = Join-Path $env:RUNNER_TEMP previous-bundle
$target = Join-Path $env:RUNNER_TEMP 'MenuUpgrade'
$portable = Join-Path $env:RUNNER_TEMP 'MenuData'
New-Item -ItemType Directory -Path $old,$portable | Out-Null
$previousSetup = "deziromenu-$before-windows-amd64-setup.exe"
gh release download "v$before" --repo qiyuanhuakai/deziromenu --dir $old --pattern $previousSetup --pattern 'SHA256SUMS.txt' --pattern '*.sigstore.json'
if ($LASTEXITCODE) { throw 'Previous release unavailable' }
$env:DEZIROMENU_VERIFY_DIR = $old
$env:DEZIROMENU_VERIFY_VERSION = $before
$env:DEZIROMENU_VERIFY_SUBSET = '1'
go test -count=1 -v ./internal/updater -run '^TestAttestedRelease$'
if ($LASTEXITCODE) { throw 'Previous release verification failed' }

function Install-MenuTestPackage([string]$Path,[string]$ExpectedVersion) {
    $process = Start-Process -WindowStyle Hidden -FilePath $Path -ArgumentList "/S /D=$target" -PassThru
    if (!$process.WaitForExit(60000) -or $process.ExitCode -ne 0) { throw "Installer failed for $ExpectedVersion" }
    if ((Get-Item "$target\deziromenu.exe").VersionInfo.ProductVersion -cne $ExpectedVersion) { throw 'Installed product version mismatch' }
    $v = (& "$target\deziromenuctl.exe" --version --json | ConvertFrom-Json)
    if ($LASTEXITCODE -or $v.app_version -cne $ExpectedVersion) { throw "CLI mismatch $($v | ConvertTo-Json)" }
}

Install-MenuTestPackage (Join-Path $old $previousSetup) $before
$marker = Join-Path $portable 'user-data'
Set-Content -LiteralPath $marker -Value 'keep'
$setup = Get-Item "dist\deziromenu-$version-windows-amd64-setup.exe"
if ($setup.VersionInfo.FileVersion -ne $numeric -or $setup.VersionInfo.ProductVersion -cne $version) { throw 'NSIS metadata mismatch' }
Install-MenuTestPackage $setup.FullName $version
foreach ($image in 'deziromenu','deziromenud','deziromenuctl','deziromenu-worker') {
    $info = (Get-Item "$target\$image.exe").VersionInfo
    if ($info.FileVersion -ne $numeric -or $info.ProductVersion -cne $version) { throw "Installed $image metadata mismatch" }
}
$ctl = "$target\deziromenuctl.exe"
foreach ($file in (Get-Content -LiteralPath 'packaging\guides.list')) {
    if (!(Test-Path -LiteralPath "$target\docs\$file" -PathType Leaf)) { throw "Guide missing from installer $file" }
}
foreach ($sample in 'local-text','greetings','projects','text-preview','git-version') {
    $reply = & $ctl --portable $portable plugins validate "$target\docs\plugin-sdk\examples\$sample" --json | ConvertFrom-Json
    if ($LASTEXITCODE -or !$reply.valid -or $reply.id -cne "example.$sample") { throw "Installed SDK example invalid $sample" }
}
$list = & $ctl --portable $portable --start-menu commands list --json | ConvertFrom-Json
if ($LASTEXITCODE -or $list.commands.id -notcontains 'core.version') { throw 'Background menu unavailable' }
$reply = & $ctl --portable $portable commands invoke core.version --json | ConvertFrom-Json
if ($LASTEXITCODE -or $reply.outcome.text -cne "DeziroMenu v$version") { throw 'IPC command failed' }
if (Get-Process -Name deziromenu-worker -ErrorAction SilentlyContinue) { throw 'Unexpected persistent worker' }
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
if ((Get-Content -LiteralPath $marker) -ne 'keep') { throw 'Upgrade changed user data' }
$uninstall = Start-Process -WindowStyle Hidden -FilePath "$target\Uninstall.exe" -ArgumentList "/S _?=$target" -PassThru
if (!$uninstall.WaitForExit(60000) -or $uninstall.ExitCode) { throw 'Silent uninstall failed' }
if (Test-Path -LiteralPath "$target\deziromenu-worker.exe") { throw 'Worker left over on uninstall' }
if ((Get-Content -LiteralPath $marker) -ne 'keep') { throw 'Uninstaller changed user data' }
if (Test-Path -LiteralPath "$target\docs\plugin-sdk\README.md") { throw 'Installed guide still present' }
Write-Host "Verified $before -> $version, reinstallation, menu IPC and removal"
