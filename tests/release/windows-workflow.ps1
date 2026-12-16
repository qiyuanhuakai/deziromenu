# Exercise only a disposable hosted runner's desktop and clipboard.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'Disposable Windows runner required' }
$env:BIN_DIR = (Resolve-Path -LiteralPath 'dist\win-stage-amd64').Path
$env:ARTIFACTS = Join-Path $env:RUNNER_TEMP 'desktop-workflow'
$exe = Join-Path $env:RUNNER_TEMP workflow.exe
if (!(Test-Path -LiteralPath (Join-Path $env:RUNNER_TEMP transfer.exe))) { throw 'Missing native transfer test receiver' }
go build -tags mygo_nowebview -o "$exe" ./tests/desktop/workflow
if ($LASTEXITCODE) { throw 'Desktop workflow build failed' }
$env:DEZIROMENU_SMOKE_DRAG = '1'
try { & $exe } finally { Remove-Item Env:DEZIROMENU_SMOKE_DRAG }
if ($LASTEXITCODE) { throw 'Desktop workflow failed' }
foreach ($name in '23-files', '24-preview-text', '25-preview-image', '26-jump', '27-reopen', '28-quicklink', '29-snippet', '30-bookmarks', '32-preview-md', '32-preview-svg', '32-preview-typ') {
    if ((Get-Item -LiteralPath (Join-Path $env:ARTIFACTS "$name.png")).Length -le 1024) { throw "Missing capture for $name" }
}
