<#
.SYNOPSIS
    Signs DeziroMenu Windows executables and NSIS installers with SHA-256 Authenticode + RFC 3161 timestamp.

.DESCRIPTION
    Certificate selection priority:
      1. Environment variable DEZIRO_SIGN_PFX (with optional DEZIRO_SIGN_PASSWORD) — commercial CA / EV PFX.
      2. Environment variable DEZIRO_SIGN_THUMBPRINT — certificate in Cert:\CurrentUser\My or Cert:\LocalMachine\My.
      3. Existing "CN=DeziroMenu Code Signing, O=Deziro Project" cert in Cert:\CurrentUser\My (reused across releases).
      4. Automatically generates a dedicated RSA-3072 SHA-256 Code Signing certificate (EKU 1.3.6.1.5.5.7.3.3)
         in Cert:\CurrentUser\My when no commercial cert is configured (private key never touches the git repo).

    Exports the public certificate (.cer) when -ExportCertPath is specified so users can optionally
    verify or trust it, or maintainers can plug in a commercial CA cert via DEZIRO_SIGN_PFX / DEZIRO_SIGN_THUMBPRINT.

.EXAMPLE
    .\scripts\sign-windows.ps1 -Paths .\bin\deziromenu.exe, .\bin\deziromenud.exe -ExportCertPath .\tmp\DeziroMenu-CodeSigning.cer
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string[]]$Paths,

    [string]$TimestampUrl = "http://timestamp.digicert.com",

    [string]$FallbackTimestampUrl = "http://timestamp.sectigo.com",

    [string]$ExportCertPath = "",

    [switch]$NoTimestamp,

    [bool]$AllowSelfSigned = $true
)

$ErrorActionPreference = 'Stop'

function Find-SignTool {
    $cmd = Get-Command signtool.exe -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $kitsRoot = "C:\Program Files (x86)\Windows Kits\10\bin"
    if (Test-Path $kitsRoot) {
        $found = Get-ChildItem $kitsRoot -Recurse -Filter signtool.exe -ErrorAction SilentlyContinue |
            Where-Object { $_.FullName -match '\\x64\\signtool\.exe$' } |
            Sort-Object FullName -Descending |
            Select-Object -First 1
        if ($found) { return $found.FullName }
    }
    return $null
}

function Resolve-TargetFiles([string[]]$InputPaths) {
    $result = New-Object System.Collections.Generic.List[string]
    foreach ($p in $InputPaths) {
        if (-not (Test-Path $p)) {
            throw "Target path not found: $p"
        }
        $item = Get-Item $p
        if ($item.PSIsContainer) {
            Get-ChildItem $item.FullName -File -Filter "*.exe" | ForEach-Object {
                $result.Add($_.FullName)
            }
        } else {
            $result.Add($item.FullName)
        }
    }
    if ($result.Count -eq 0) {
        throw "No .exe files found in specified -Paths."
    }
    return $result
}

$targets = Resolve-TargetFiles $Paths
$signTool = Find-SignTool

$pfxPath = $env:DEZIRO_SIGN_PFX
$pfxPassword = $env:DEZIRO_SIGN_PASSWORD
$thumbprint = $env:DEZIRO_SIGN_THUMBPRINT
$certObj = $null
$certMode = ""

if ($pfxPath) {
    if (-not (Test-Path $pfxPath)) {
        throw "DEZIRO_SIGN_PFX file not found: $pfxPath"
    }
    $certMode = "pfx"
    $flags = [System.Security.Cryptography.X509Certificates.X509KeyStorageFlags]::EphemeralKeySet
    $certObj = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2($pfxPath, $pfxPassword, $flags)
    Write-Output "[sign] Using PFX certificate: $($certObj.Subject) (Thumbprint=$($certObj.Thumbprint))"
} elseif ($thumbprint) {
    $cleanThumb = ($thumbprint -replace '\s+', '').ToUpperInvariant()
    $certObj = Get-Item "Cert:\CurrentUser\My\$cleanThumb" -ErrorAction SilentlyContinue
    if (-not $certObj) {
        $certObj = Get-Item "Cert:\LocalMachine\My\$cleanThumb" -ErrorAction SilentlyContinue
    }
    if (-not $certObj) {
        throw "Code signing certificate with thumbprint $cleanThumb not found in CurrentUser\My or LocalMachine\My."
    }
    $certMode = "store"
    Write-Output "[sign] Using store certificate: $($certObj.Subject) (Thumbprint=$($certObj.Thumbprint))"
} else {
    $existing = Get-ChildItem Cert:\CurrentUser\My -CodeSigningCert -ErrorAction SilentlyContinue |
        Where-Object { $_.Subject -like "*CN=DeziroMenu Code Signing*" -and $_.HasPrivateKey -and $_.NotAfter -gt (Get-Date).AddDays(30) } |
        Sort-Object NotAfter -Descending |
        Select-Object -First 1

    if ($existing) {
        $certObj = $existing
        $certMode = "selfsigned"
        Write-Output "[sign] Reusing existing code-signing cert: $($certObj.Subject) (Thumbprint=$($certObj.Thumbprint), Expires=$($certObj.NotAfter.ToString('yyyy-MM-dd')))"
    } elseif ($AllowSelfSigned) {
        Write-Output "[sign] No commercial cert configured; generating dedicated RSA-3072 SHA-256 Code Signing certificate in Cert:\CurrentUser\My..."
        $certObj = New-SelfSignedCertificate `
            -Type CodeSigningCert `
            -Subject "CN=DeziroMenu Code Signing, O=Deziro Project" `
            -FriendlyName "DeziroMenu Code Signing" `
            -KeyAlgorithm RSA `
            -KeyLength 3072 `
            -HashAlgorithm SHA256 `
            -KeyUsage DigitalSignature `
            -NotAfter (Get-Date).AddYears(3) `
            -CertStoreLocation "Cert:\CurrentUser\My"
        $certMode = "selfsigned"
        Write-Output "[sign] Created certificate: $($certObj.Subject) (Thumbprint=$($certObj.Thumbprint), Expires=$($certObj.NotAfter.ToString('yyyy-MM-dd')))"
    } else {
        throw "No code signing certificate configured (set DEZIRO_SIGN_PFX or DEZIRO_SIGN_THUMBPRINT)."
    }
}

if ($ExportCertPath) {
    $expDir = Split-Path -Parent $ExportCertPath
    if ($expDir -and -not (Test-Path $expDir)) {
        New-Item -ItemType Directory -Force -Path $expDir | Out-Null
    }
    $pubBytes = $certObj.Export([System.Security.Cryptography.X509Certificates.X509ContentType]::Cert)
    [System.IO.File]::WriteAllBytes($ExportCertPath, $pubBytes)
    Write-Output "[sign] Exported public certificate (DER .cer, NO private key) -> $ExportCertPath"
}

function Invoke-SignFile([string]$FilePath) {
    $tsServers = @()
    if (-not $NoTimestamp) {
        if ($TimestampUrl) { $tsServers += $TimestampUrl }
        if ($FallbackTimestampUrl -and $FallbackTimestampUrl -ne $TimestampUrl) { $tsServers += $FallbackTimestampUrl }
    }

    if ($signTool) {
        $baseArgs = @("sign", "/fd", "SHA256", "/d", "DeziroMenu", "/du", "https://github.com/qiyuanhuakai/deziromenu")
        if ($certMode -eq "pfx") {
            $baseArgs += @("/f", $pfxPath)
            if ($pfxPassword) { $baseArgs += @("/p", $pfxPassword) }
        } else {
            $baseArgs += @("/sha1", $certObj.Thumbprint)
        }

        $signed = $false
        foreach ($ts in $tsServers) {
            $args = $baseArgs + @("/tr", $ts, "/td", "SHA256", $FilePath)
            & $signTool @args | Out-Null
            if ($LASTEXITCODE -eq 0) {
                $signed = $true
                break
            }
            Write-Warning "[sign] signtool timestamp via $ts failed for $(Split-Path -Leaf $FilePath); trying next..."
        }
        if (-not $signed) {
            $args = $baseArgs + @($FilePath)
            & $signTool @args | Out-Null
            if ($LASTEXITCODE -ne 0) {
                throw "signtool failed for $FilePath (exit=$LASTEXITCODE)"
            }
            if ($tsServers.Count -gt 0) {
                Write-Warning "[sign] Signed $(Split-Path -Leaf $FilePath) without RFC 3161 timestamp (timestamp servers unreachable)."
            }
        }
    } else {
        $signed = $false
        foreach ($ts in $tsServers) {
            $res = Set-AuthenticodeSignature -FilePath $FilePath -Certificate $certObj -HashAlgorithm SHA256 -TimestampServer $ts
            if ($res.SignerCertificate -and $res.Status -ne 'HashMismatch' -and $res.Status -ne 'NotSigned') {
                $signed = $true
                break
            }
        }
        if (-not $signed) {
            $res = Set-AuthenticodeSignature -FilePath $FilePath -Certificate $certObj -HashAlgorithm SHA256
            if (-not $res.SignerCertificate -or $res.Status -eq 'HashMismatch' -or $res.Status -eq 'NotSigned') {
                throw "Set-AuthenticodeSignature failed for ${FilePath}: $($res.Status) $($res.StatusMessage)"
            }
        }
    }

    $verify = Get-AuthenticodeSignature -FilePath $FilePath
    if (-not $verify.SignerCertificate) {
        throw "Signature verification failed (no signer certificate) on $FilePath"
    }
    if ($verify.Status -eq 'HashMismatch' -or $verify.Status -eq 'NotSigned') {
        throw "Signature verification failed on ${FilePath}: $($verify.Status) - $($verify.StatusMessage)"
    }
    $tsInfo = if ($verify.TimeStamperCertificate) { "timestamped=$($verify.TimeStamperCertificate.Subject)" } else { "timestamped=none" }
    Write-Output ("  SIGNED {0,-44} Status={1,-12} Alg={2} Thumbprint={3} ({4})" -f (Split-Path -Leaf $FilePath), $verify.Status, $verify.SignatureType, $verify.SignerCertificate.Thumbprint, $tsInfo)
}

Write-Output "[sign] Signing $($targets.Count) Windows binary/installer file(s) using $(if ($signTool) { "signtool ($signTool)" } else { 'Set-AuthenticodeSignature' })..."
foreach ($f in $targets) {
    Invoke-SignFile $f
}
Write-Output "[sign] Completed signing $($targets.Count) file(s) (mode=$certMode)."
