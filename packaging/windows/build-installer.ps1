[CmdletBinding()]
param(
    [string]$Version,
    [ValidateSet('amd64', 'arm64')][string[]]$Arches = @('amd64','arm64'),
    [switch]$StageOnly,
    [switch]$PackageOnly,
    [switch]$Sign,
    [switch]$RequireSigned,
    [switch]$UseWSL
)

$ErrorActionPreference = 'Stop'
if ($StageOnly -and $PackageOnly) { throw 'Choose either -StageOnly or -PackageOnly.' }
$RootDir = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$canonical = (& go run "$RootDir\scripts\version.go" -format app)
if ($LASTEXITCODE -or !$canonical -or ($Version -and $Version -cne $canonical)) { throw "Expected canonical application version $canonical" }
$Version = $canonical
$numericVersion = (& go run "$RootDir\scripts\version.go" -format pe)
if ($LASTEXITCODE) { throw 'Invalid PE version' }
$DistDir = Join-Path $RootDir 'dist'
$Signer = Join-Path $RootDir 'scripts\sign-windows.ps1'
$ImageNames = @('deziromenu.exe','deziromenud.exe','deziromenuctl.exe','deziromenu-worker.exe','seekfs.exe')
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

function New-WindowsStage([string]$Arch, [string]$StageDir) {
    New-Item -ItemType Directory -Force -Path $StageDir | Out-Null
    # Only remove obsolete staging outputs, never a user-configured directory.
    foreach ($name in @('deziromenu-extractor.exe','deziromenu-ntfs-helper.exe')) {
        $old = Join-Path $StageDir $name
        if (Test-Path -LiteralPath $old -PathType Leaf) { Remove-Item -LiteralPath $old }
    }
    Write-Host "[build] Windows/$Arch $Version"
    $oldOS, $oldArch, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
    try {
        $env:GOOS = 'windows'
        $env:GOARCH = $Arch
        $env:CGO_ENABLED = '0'
        foreach ($app in @('deziromenu','deziromenud','deziromenuctl','deziromenu-worker')) {
            $flags = "-s -w -X main.version=$Version"
            if ($app -eq 'deziromenu') { $flags += ' -H=windowsgui' }
            & go build -tags "mygo_nowebview,moeluanojit" -trimpath -ldflags $flags -o "$StageDir\$app.exe" "./cmd/$app"
            if ($LASTEXITCODE) { throw "Build failed for $app on $Arch" }
        }
        # Use the host toolchain for go run even when targeting Windows ARM64.
        $env:GOOS = $null
        $env:GOARCH = $null
        & go run ./scripts/build_seekfs.go -arch $Arch -out "$StageDir\seekfs.exe"
        if ($LASTEXITCODE) { throw "Failed to build seekfs for $Arch" }
    } finally {
        $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCGO
    }
    & go run ./scripts/stage_guides.go $StageDir
    if ($LASTEXITCODE) { throw 'Unable to stage documentation and plugin SDK' }
    Copy-Item -LiteralPath 'packaging\README.md','LICENSE','THIRD_PARTY_NOTICES.md' -Destination $StageDir -Force
}

function New-NSISPackage([string]$Arch, [string]$StageDir, [string]$OutputFile) {
    $makensis = (Get-Command 'makensis.exe' -ErrorAction SilentlyContinue).Source
    if (-not $makensis) { $makensis = "${env:ProgramFiles(x86)}\NSIS\makensis.exe" }
    if ($UseWSL) {
        $wslRoot = (& wsl.exe --exec pwd).Trim()
        if ($LASTEXITCODE -or -not $wslRoot) { throw 'Cannot locate project in WSL.' }
        $nsis = if ($env:DEZIRO_WSL_MAKENSIS) { $env:DEZIRO_WSL_MAKENSIS } else { 'makensis' }
        $nsisArgs = @('-V2', "-DVERSION=$Version", "-DNUMERIC_VERSION=$numericVersion", "-DARCH=$Arch", "-DSTAGE_DIR=$wslRoot/dist/win-stage-$Arch",
            "-DICON_PATH=$wslRoot/packaging/icons/deziromenu.ico", "-DOUT_FILE=$wslRoot/dist/$(Split-Path $OutputFile -Leaf)",
            "$wslRoot/packaging/windows/deziromenu.nsi")
        if ($env:DEZIRO_WSL_NSISDIR) {
            & wsl.exe --exec env "NSISDIR=$env:DEZIRO_WSL_NSISDIR" $nsis @nsisArgs
        } else {
            & wsl.exe --exec $nsis @nsisArgs
        }
    } elseif (Test-Path -LiteralPath $makensis -PathType Leaf) {
        & $makensis /V2 "/DVERSION=$Version" "/DNUMERIC_VERSION=$numericVersion" "/DARCH=$Arch" "/DSTAGE_DIR=$StageDir" "/DICON_PATH=$RootDir\packaging\icons\deziromenu.ico" "/DOUT_FILE=$OutputFile" "$PSScriptRoot\deziromenu.nsi"
    } elseif (Get-Command docker -ErrorAction SilentlyContinue) {
        $cmd = "apt-get update -qq && apt-get install -y -qq nsis && makensis -V2 -DVERSION=$Version -DNUMERIC_VERSION=$numericVersion -DARCH=$Arch -DSTAGE_DIR=/work/dist/win-stage-$Arch -DICON_PATH=/work/packaging/icons/deziromenu.ico -DOUT_FILE=/work/dist/$(Split-Path $OutputFile -Leaf) /work/packaging/windows/deziromenu.nsi"
        & docker run --rm -v "${RootDir}:/work" ubuntu:24.04 bash -c $cmd
    } else {
        throw 'Install NSIS, pass -UseWSL with NSIS installed in WSL, or use Docker.'
    }
    if ($LASTEXITCODE -or -not (Test-Path -LiteralPath $OutputFile -PathType Leaf)) { throw "NSIS failed for $Arch" }
}

Push-Location $RootDir
try {
    if (-not $PackageOnly) {
        # Go embeds the .syso version resources independently of -ldflags.
        & go run ./scripts/gen_winres.go -version $Version
        if ($LASTEXITCODE) { throw "Failed to generate Windows resources for $Version" }
    }
    foreach ($arch in $Arches) {
        $stage = Join-Path $DistDir "win-stage-$arch"
        if (-not $PackageOnly) { New-WindowsStage $arch $stage }
        $images = @($ImageNames | ForEach-Object { (Get-Item -LiteralPath (Join-Path $stage $_)).FullName })
        $invalid = Get-ChildItem -LiteralPath $stage -File | Where-Object {
            $_.Name -like '*WebView2*' -or ($_.Extension -eq '.exe' -and $_.Name -notin $ImageNames)
        }
        if ($invalid) { throw "Unexpected staging files in $stage ($($invalid.Name -join ', '))" }
        & go run ./scripts/verify_winres.go -arch $arch @images
        if ($LASTEXITCODE) { throw "PE validation failed for $arch" }
        # SeekFS carries its own upstream version.
        foreach ($image in $images) {
            if ((Split-Path -Leaf $image) -eq 'seekfs.exe') { continue }
            $product = (Get-Item -LiteralPath $image).VersionInfo.ProductVersion
            if ((Get-Item -LiteralPath $image).VersionInfo.FileVersion -ne $numericVersion) { throw "Incorrect PE file version in $image" }
            if ($product -cne $Version) { throw "Expected version $Version in $image, found '$product'" }
        }
        if ($Sign) { & $Signer -Paths $images }
        elseif ($RequireSigned) { & $Signer -VerifyOnly -Paths $images }
        if ($StageOnly) { continue }
        $setup = Join-Path $DistDir "deziromenu-$Version-windows-$arch-setup.exe"
        New-NSISPackage $arch $stage $setup
        if ($Sign) { & $Signer -Paths $setup }
        else { Write-Host '[build] Installer needs external signing before distribution.' }
        Write-Host "[build] $setup"
    }
} finally {
    Pop-Location
}
