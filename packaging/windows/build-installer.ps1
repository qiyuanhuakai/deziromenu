[CmdletBinding()]
param(
    [string]$Version = "0.0.1",
    [string]$Arch = "amd64"
)

$ErrorActionPreference = "Stop"
$RootDir = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$DistDir = Join-Path $RootDir "dist"
$StageDir = Join-Path $DistDir "win-stage"

New-Item -ItemType Directory -Force -Path $StageDir | Out-Null
Get-ChildItem -Path $StageDir -Force | Remove-Item -Recurse -Force

$env:GOOS = "windows"
$env:GOARCH = $Arch
$GuiLdFlags = "-s -w -H windowsgui -X main.version=$Version"
$CliLdFlags = "-s -w -X main.version=$Version"

Write-Host "[deziromenu] Building Windows ($Arch) Native UI binaries (-tags mygo_nowebview, zero WebView2)..."
Push-Location $RootDir
try {
    & go build -tags mygo_nowebview -ldflags $GuiLdFlags -o (Join-Path $StageDir "deziromenu.exe") ./cmd/deziromenu
    if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu.exe" }

    & go build -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenud.exe") ./cmd/deziromenud
    if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenud.exe" }

    & go build -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenuctl.exe") ./cmd/deziromenuctl
    if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenuctl.exe" }

    & go build -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenu-extractor.exe") ./cmd/deziromenu-extractor
    if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu-extractor.exe" }

    & go build -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenu-ntfs-helper.exe") ./cmd/deziromenu-ntfs-helper
    if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu-ntfs-helper.exe" }
}
finally {
    Pop-Location
}

# Verify no WebView2 artifacts are staged (Spec §17.2 AC-REL-03)
$WebViewFiles = Get-ChildItem -Path $StageDir -Filter "*WebView2*" -ErrorAction SilentlyContinue
if ($WebViewFiles) {
    throw "Unexpected WebView2 dependency staged: $($WebViewFiles.Name -join ', ')"
}

Copy-Item (Join-Path $RootDir "packaging\README.md") (Join-Path $StageDir "README.md") -Force
if (Test-Path (Join-Path $RootDir "THIRD_PARTY_NOTICES.md")) {
    Copy-Item (Join-Path $RootDir "THIRD_PARTY_NOTICES.md") (Join-Path $StageDir "THIRD_PARTY_NOTICES.md") -Force
}

# Build Inno Setup installer if ISCC.exe is installed; otherwise emit a self-contained PowerShell user installer bundle.
$Iscc = Get-Command "ISCC.exe" -ErrorAction SilentlyContinue
if (-not $Iscc) {
    $DefaultIscc = "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe"
    if (Test-Path $DefaultIscc) { $Iscc = Get-Item $DefaultIscc }
}

if ($Iscc) {
    Write-Host "[deziromenu] Running Inno Setup compiler..."
    & $Iscc.FullName "/DMyAppVersion=$Version" (Join-Path $PSScriptRoot "deziromenu.iss")
    if ($LASTEXITCODE -ne 0) { throw "Inno Setup build failed" }
}
else {
    Write-Host "[deziromenu] ISCC.exe not found; generating PowerShell user-level installer bundle..."
    $BundleDir = Join-Path $DistDir "DeziroMenu-$Version-windows-$Arch-installer"
    if (Test-Path $BundleDir) { Remove-Item -Recurse -Force $BundleDir }
    New-Item -ItemType Directory -Force -Path $BundleDir | Out-Null
    Copy-Item (Join-Path $StageDir "*") $BundleDir -Force

    @'
param([switch]$Autostart)
$ErrorActionPreference = "Stop"
$InstallDir = Join-Path $env:LOCALAPPDATA "Programs\DeziroMenu"
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
Copy-Item (Join-Path $PSScriptRoot "*.exe") $InstallDir -Force
Copy-Item (Join-Path $PSScriptRoot "*.md") $InstallDir -Force -ErrorAction SilentlyContinue

$StartMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs"
$Wsh = New-Object -ComObject WScript.Shell
$Shortcut = $Wsh.CreateShortcut((Join-Path $StartMenu "DeziroMenu.lnk"))
$Shortcut.TargetPath = Join-Path $InstallDir "deziromenu.exe"
$Shortcut.Arguments = "--show"
$Shortcut.WorkingDirectory = $InstallDir
$Shortcut.Save()

if ($Autostart) {
    Set-ItemProperty -Path "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run" -Name "DeziroMenu" -Value "`"$(Join-Path $InstallDir 'deziromenu.exe')`""
}
Write-Host "Installed DeziroMenu to $InstallDir"
'@ | Set-Content -Encoding UTF8 (Join-Path $BundleDir "Install-DeziroMenu.ps1")

    @'
param([switch]$PurgeData)
$ErrorActionPreference = "Stop"
$InstallDir = Join-Path $env:LOCALAPPDATA "Programs\DeziroMenu"
Remove-ItemProperty -Path "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run" -Name "DeziroMenu" -ErrorAction SilentlyContinue
Remove-Item (Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\DeziroMenu.lnk") -Force -ErrorAction SilentlyContinue
if (Test-Path $InstallDir) { Remove-Item -Recurse -Force $InstallDir }
if ($PurgeData) {
    $DataDir = Join-Path $env:LOCALAPPDATA "DeziroMenu"
    if (Test-Path $DataDir) { Remove-Item -Recurse -Force $DataDir }
    Write-Host "Removed DeziroMenu binaries and application data (indexed user files untouched)."
}
else {
    Write-Host "Removed DeziroMenu binaries. User data in %LOCALAPPDATA%\DeziroMenu preserved (pass -PurgeData to clear)."
}
'@ | Set-Content -Encoding UTF8 (Join-Path $BundleDir "Uninstall-DeziroMenu.ps1")

    $ZipPath = Join-Path $DistDir "DeziroMenu-$Version-windows-$Arch-installer.zip"
    if (Test-Path $ZipPath) { Remove-Item -Force $ZipPath }
    Compress-Archive -Path (Join-Path $BundleDir "*") -DestinationPath $ZipPath
    Write-Host "[deziromenu] Created $ZipPath"
}
