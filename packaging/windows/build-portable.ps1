[CmdletBinding()]
param(
    [string]$Version = "0.0.1",
    [string]$Arch = "amd64"
)

$ErrorActionPreference = "Stop"
$RootDir = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$DistDir = Join-Path $RootDir "dist"
$PortableName = "DeziroMenu-$Version-windows-$Arch-portable"
$StageDir = Join-Path $DistDir $PortableName

if (Test-Path $StageDir) { Remove-Item -Recurse -Force $StageDir }
New-Item -ItemType Directory -Force -Path $StageDir | Out-Null

$env:GOOS = "windows"
$env:GOARCH = $Arch
$GuiLdFlags = "-s -w -H windowsgui -X main.version=$Version"
$CliLdFlags = "-s -w -X main.version=$Version"

Write-Host "[deziromenu] Building Windows ($Arch) Portable ZIP (-tags mygo_nowebview)..."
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

New-Item -ItemType Directory -Force -Path (Join-Path $StageDir "data") | Out-Null
"@echo off`r`nstart `"`" `"%~dp0deziromenu.exe`" --portable --show`r`n" | Set-Content -Encoding ASCII (Join-Path $StageDir "Launch-DeziroMenu-Portable.cmd")

@"
DeziroMenu $Version Portable Edition (Windows $Arch)
====================================================

1. Run Launch-DeziroMenu-Portable.cmd or:
       deziromenu.exe --portable --show

2. Writable Data Directory:
   All configuration, app overrides, history, and local index files are stored
   under the .\data\ directory next to deziromenu.exe.

3. Storage Recommendation (Spec §17.2):
   Place this portable folder on a local writable drive (SSD/HDD/USB).
   Network shares (UNC/SMB) are NOT supported as default index storage.

4. Matching Binaries:
   Keep deziromenu.exe, deziromenud.exe, deziromenuctl.exe,
   deziromenu-extractor.exe, and deziromenu-ntfs-helper.exe together in the
   same directory so versions match.
"@ | Set-Content -Encoding UTF8 (Join-Path $StageDir "PORTABLE.txt")

Copy-Item (Join-Path $RootDir "packaging\README.md") (Join-Path $StageDir "README.md") -Force
if (Test-Path (Join-Path $RootDir "THIRD_PARTY_NOTICES.md")) {
    Copy-Item (Join-Path $RootDir "THIRD_PARTY_NOTICES.md") (Join-Path $StageDir "THIRD_PARTY_NOTICES.md") -Force
}

$OutZip = Join-Path $DistDir "$PortableName.zip"
if (Test-Path $OutZip) { Remove-Item -Force $OutZip }
Compress-Archive -Path $StageDir -DestinationPath $OutZip
Write-Host "[deziromenu] Created $OutZip"
