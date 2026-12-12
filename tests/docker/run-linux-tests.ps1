$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$ImageName = "deziromenu-linux-test:ubuntu2404-go1.27.5"

Write-Host "Building Linux test image $ImageName..."
docker build -f (Join-Path $PSScriptRoot "Dockerfile.linux-test") -t $ImageName $RepoRoot

Write-Host "Running real Linux tests inside container (non-root user deziro + otheruser)..."
docker run --rm `
  -v "${RepoRoot}:/workspace:ro" `
  $ImageName bash /workspace/tests/docker/run-linux-tests.sh
