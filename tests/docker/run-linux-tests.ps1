param(
    [ValidateSet('quick','full')][string]$Profile = 'quick',
    [ValidateSet('x11','wayland','all')][string]$Display = 'x11'
)
$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$ImageName = "deziromenu-linux-test:020"
$Output = Join-Path $RepoRoot "dist\linux-verification"
New-Item -ItemType Directory -Force -Path $Output | Out-Null
docker build -f (Join-Path $PSScriptRoot "Dockerfile.linux-test") -t $ImageName $RepoRoot
if ($LASTEXITCODE) { exit $LASTEXITCODE }
docker run --rm --network=none -e "TEST_PROFILE=$Profile" -e "TEST_DISPLAY=$Display" -e ARTIFACTS=/artifacts -v "${RepoRoot}:/workspace:ro" -v "${Output}:/artifacts" $ImageName
exit $LASTEXITCODE
