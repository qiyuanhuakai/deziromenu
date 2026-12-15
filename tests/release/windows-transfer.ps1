# This test owns the clipboard of a disposable CI session only.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'Disposable Windows runner required' }
$exe = Join-Path $env:RUNNER_TEMP transfer.exe
go build -tags mygo_nowebview -o "$exe" ./tests/desktop/transfer
if ($LASTEXITCODE) { throw 'Native transfer build failed' }
$one = Join-Path $env:RUNNER_TEMP '文件 #100%.txt'
$two = Join-Path $env:RUNNER_TEMP 'Folder + two'
Set-Content -LiteralPath $one -Value 'one'
New-Item -ItemType Directory -Path $two | Out-Null
$ready = Join-Path $env:RUNNER_TEMP 'source.log'
$sender = Start-Process -WindowStyle Hidden -FilePath $exe -ArgumentList "source `"$one`" `"$two`"" -RedirectStandardOutput $ready -PassThru
try {
    $deadline = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $deadline -and !(Select-String -LiteralPath $ready -Pattern 'READY' -Quiet)) { Start-Sleep -Milliseconds 100 }
    if ($sender.HasExited) { throw 'Sender exited' }
    & $exe read $one $two
    if ($LASTEXITCODE) { throw 'Clipboard receiver failed' }
} finally {
    if (!$sender.HasExited) { $sender.Kill() }
    $sender.Dispose()
}

$env:DEZIROMENU_NATIVE_PASTE_TEST='1'
try {
    go test -v -count=1 -tags mygo_nowebview ./internal/desktop/windows -run '^TestHostedWin32Paste$'
    if ($LASTEXITCODE) { throw 'Win32 paste regression' }
} finally {
    Remove-Item Env:DEZIROMENU_NATIVE_PASTE_TEST
}
