<#
.SYNOPSIS
    Sign with a configured code signing certificate, or verify previously signed files.
.DESCRIPTION
    For local signing configure DEZIRO_SIGN_THUMBPRINT (CurrentUser/My or
    LocalMachine/My) or DEZIRO_SIGN_PFX and DEZIRO_SIGN_PASSWORD. No certificates
    are created or trusted by this script. Run -VerifyOnly after cloud signing.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string[]]$Paths,
    [string]$TimestampUrl = 'http://timestamp.digicert.com',
    [switch]$VerifyOnly
)

$ErrorActionPreference = 'Stop'

function Find-WindowsSignTool {
    $cmd = Get-Command signtool.exe -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $kits = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\bin'
    $tool = Get-ChildItem -Path "$kits\*\x64\signtool.exe" -File -ErrorAction SilentlyContinue |
        Sort-Object FullName -Descending | Select-Object -First 1
    if (-not $tool) { throw 'Install SignTool from the Windows SDK.' }
    return $tool.FullName
}

function Get-LocalSigner {
    if ($env:DEZIRO_SIGN_PFX) {
        $file = (Get-Item -LiteralPath $env:DEZIRO_SIGN_PFX).FullName
        # Keep the password out of process command lines. No PersistKeySet or
        # import into a certificate store. Release the key in the finally block.
        return [System.Security.Cryptography.X509Certificates.X509Certificate2]::new(
            $file, $env:DEZIRO_SIGN_PASSWORD,
            [System.Security.Cryptography.X509Certificates.X509KeyStorageFlags]::UserKeySet)
    }
    $thumb = $env:DEZIRO_SIGN_THUMBPRINT -replace '\s+', ''
    if ($thumb -notmatch '^[0-9a-fA-F]{40}$') {
        throw 'Configure DEZIRO_SIGN_THUMBPRINT or DEZIRO_SIGN_PFX for trusted Windows code signing.'
    }
    foreach ($store in @('Cert:\CurrentUser\My','Cert:\LocalMachine\My')) {
        $cert = Get-Item -LiteralPath "$store\$thumb" -ErrorAction SilentlyContinue
        if ($cert -and $cert.HasPrivateKey) { return $cert }
    }
    throw 'Code signing certificate or private key unavailable.'
}

$targets = @(foreach ($path in $Paths) {
    $item = Get-Item -LiteralPath $path
    if ($item.PSIsContainer) {
        Get-ChildItem -LiteralPath $item.FullName -File -Filter '*.exe'
    } elseif ($item.Extension -eq '.exe') {
        $item
    } else {
        throw "Expected an executable or directory at $path"
    }
})
if (-not $targets) { throw 'No executables found.' }
$tool = Find-WindowsSignTool
$cert = $null
try {
    if (-not $VerifyOnly) {
        $cert = Get-LocalSigner
        if (-not $cert.HasPrivateKey -or $cert.Subject -eq $cert.Issuer -or
            $cert.NotAfter -le (Get-Date) -or $cert.NotBefore -gt (Get-Date)) {
            throw 'Refusing to sign with an invalid or self-signed certificate.'
        }
    }
    foreach ($entry in $targets) {
        $file = $entry.FullName
        if ($cert) {
            $signed = Set-AuthenticodeSignature -LiteralPath $file -Certificate $cert -HashAlgorithm SHA256 -IncludeChain NotRoot
            if ($signed.Status -ne 'Valid' -or $signed.SignerCertificate.Thumbprint -ne $cert.Thumbprint) {
                throw "Untrusted signature on $file ($($signed.StatusMessage))"
            }
            & $tool timestamp /tr $TimestampUrl /td SHA256 $file
            if ($LASTEXITCODE -ne 0) { throw "RFC 3161 timestamp failed for $file" }
        }
        $signature = Get-AuthenticodeSignature -LiteralPath $file
        if ($signature.Status -ne 'Valid' -or -not $signature.TimeStamperCertificate -or
            $signature.SignerCertificate.Subject -eq $signature.SignerCertificate.Issuer -or
            ($cert -and $cert.Thumbprint -ne $signature.SignerCertificate.Thumbprint)) {
            throw "A trusted, timestamped Authenticode signature is required on $file ($($signature.Status))"
        }
        & $tool verify /pa /all /tw $file
        if ($LASTEXITCODE -ne 0) { throw "Windows Authenticode verification failed for $file" }
        Write-Host "[verified] $($entry.Name) signed by $($signature.SignerCertificate.Subject)"
    }
} finally {
    if ($cert) { $cert.Dispose() }
}
