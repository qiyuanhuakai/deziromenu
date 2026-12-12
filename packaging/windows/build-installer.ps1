[CmdletBinding()]
param(
    [string]$Version = "0.1.3",
    [string[]]$Arches = @("amd64", "arm64")
)

$ErrorActionPreference = "Stop"
$RootDir = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$DistDir = Join-Path $RootDir "dist"
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

$GuiLdFlags = "-s -w -H=windowsgui -X main.version=$Version"
$CliLdFlags = "-s -w -X main.version=$Version"

foreach ($Arch in $Arches) {
    $StageDir = Join-Path $DistDir "win-stage-$Arch"
    if (Test-Path $StageDir) { Remove-Item -Recurse -Force $StageDir }
    New-Item -ItemType Directory -Force -Path $StageDir | Out-Null

    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    $env:CGO_ENABLED = "0"

    Write-Host "[deziromenu] Building Windows ($Arch) v$Version Native UI binaries (-tags mygo_nowebview, zero WebView2)..."
    Push-Location $RootDir
    try {
        & go build -tags mygo_nowebview -trimpath -ldflags $GuiLdFlags -o (Join-Path $StageDir "deziromenu.exe") ./cmd/deziromenu
        if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu.exe ($Arch)" }

        & go build -trimpath -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenud.exe") ./cmd/deziromenud
        if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenud.exe ($Arch)" }

        & go build -trimpath -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenuctl.exe") ./cmd/deziromenuctl
        if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenuctl.exe ($Arch)" }

        & go build -trimpath -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenu-extractor.exe") ./cmd/deziromenu-extractor
        if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu-extractor.exe ($Arch)" }

        & go build -trimpath -ldflags $CliLdFlags -o (Join-Path $StageDir "deziromenu-ntfs-helper.exe") ./cmd/deziromenu-ntfs-helper
        if ($LASTEXITCODE -ne 0) { throw "Failed to build deziromenu-ntfs-helper.exe ($Arch)" }
    }
    finally {
        Pop-Location
    }

    # Verify zero WebView2 dependencies (Spec §17.2 AC-REL-03)
    $WebViewFiles = Get-ChildItem -Path $StageDir -Filter "*WebView2*" -ErrorAction SilentlyContinue
    if ($WebViewFiles) {
        throw "Unexpected WebView2 dependency staged: $($WebViewFiles.Name -join ', ')"
    }

    Copy-Item (Join-Path $RootDir "packaging\README.md") (Join-Path $StageDir "README.md") -Force
    if (Test-Path (Join-Path $RootDir "LICENSE")) {
        Copy-Item (Join-Path $RootDir "LICENSE") (Join-Path $StageDir "LICENSE") -Force
    }
    if (Test-Path (Join-Path $RootDir "THIRD_PARTY_NOTICES.md")) {
        Copy-Item (Join-Path $RootDir "THIRD_PARTY_NOTICES.md") (Join-Path $StageDir "THIRD_PARTY_NOTICES.md") -Force
    }

    $OutExe = Join-Path $DistDir "deziromenu-$Version-windows-$Arch-setup.exe"
    $Makensis = Get-Command "makensis.exe" -ErrorAction SilentlyContinue
    if (-not $Makensis -and (Test-Path "${env:ProgramFiles(x86)}\NSIS\makensis.exe")) {
        $Makensis = Get-Item "${env:ProgramFiles(x86)}\NSIS\makensis.exe"
    }

    if ($Makensis) {
        Write-Host "[deziromenu] Packaging NSIS installer ($Arch) via local makensis..."
        & $Makensis.FullName "/DVERSION=$Version" "/DARCH=$Arch" "/DSTAGE_DIR=$StageDir" "/DICON_PATH=$(Join-Path $RootDir 'packaging\icons\deziromenu.ico')" "/DOUT_FILE=$OutExe" (Join-Path $PSScriptRoot "deziromenu.nsi")
        if ($LASTEXITCODE -ne 0) { throw "makensis failed for $Arch" }
    }
    elseif (Get-Command "docker" -ErrorAction SilentlyContinue) {
        Write-Host "[deziromenu] Packaging NSIS installer ($Arch) via Docker (ubuntu:24.04 + nsis)..."
        $cmd = "apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq nsis >/dev/null && makensis -DVERSION=$Version -DARCH=$Arch -DSTAGE_DIR=/work/dist/win-stage-$Arch -DICON_PATH=/work/packaging/icons/deziromenu.ico -DOUT_FILE=/work/dist/deziromenu-$Version-windows-$Arch-setup.exe /work/packaging/windows/deziromenu.nsi"
        & docker run --rm -v "${RootDir}:/work" ubuntu:24.04 bash -c $cmd
        if ($LASTEXITCODE -ne 0) { throw "Docker makensis failed for $Arch" }
    }
    else {
        throw "Neither makensis nor docker is available to build Windows installer ($Arch)"
    }
    Write-Host "[deziromenu] Built $OutExe"
}
