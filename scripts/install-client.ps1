<#
.SYNOPSIS
    HyperCord Windows Client & MCP CLI One-Line Installer (HTTPS-only + strict SHA-256 verification).
.EXAMPLE
    irm https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.ps1 | iex
.EXAMPLE
    & ([scriptblock]::Create((irm https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.ps1))) -Mcp
#>
param(
    [string]$Version = "",
    [string]$Repo = "nexxrt/safkjkgfasgfkdjalkaffa",
    [string]$InstallDir = "$env:LOCALAPPDATA\HyperCord",
    [switch]$Mcp,
    [switch]$McpOnly
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls13
} catch {
    # Older Windows PowerShell 5.1 / .NET Framework 4.7.2 lacks Tls13 enum; TLS 1.2 remains active.
}

if ($Repo -notmatch '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$') {
    throw "Invalid repository identifier '$Repo'."
}

function Write-Info([string]$Message) {
    Write-Host "[hypercord-client] $Message" -ForegroundColor Cyan
}

if ([string]::IsNullOrWhiteSpace($Version)) {
    Write-Info "Resolving latest stable HyperCord release..."
    $release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "HyperCordInstaller/2.0" }
    $Version = [string]$release.tag_name
}

if ($Version -notmatch '^v\d+\.\d+\.\d+$') {
    throw "Invalid release tag '$Version'. Expected vMAJOR.MINOR.PATCH."
}

$tmpDir = Join-Path ([IO.Path]::GetTempPath()) ("hypercord-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

try {
    $baseUrl = "https://github.com/$Repo/releases/download/$Version"
    $sumsPath = Join-Path $tmpDir "SHA256SUMS"
    Write-Info "Downloading SHA256SUMS for $Version..."
    Invoke-WebRequest -Uri "$baseUrl/SHA256SUMS" -OutFile $sumsPath -UseBasicParsing

    $sumsMap = @{}
    foreach ($line in (Get-Content -Path $sumsPath)) {
        if ($line -match '^([0-9a-fA-F]{64})\s+\*?(.+)$') {
            $sumsMap[$Matches[2].Trim()] = $Matches[1].ToLowerInvariant()
        }
    }

    function Download-VerifiedAsset([string]$AssetName) {
        if (-not $sumsMap.ContainsKey($AssetName)) {
            throw "Asset '$AssetName' missing from SHA256SUMS for $Version."
        }
        $expected = $sumsMap[$AssetName]
        $dest = Join-Path $tmpDir $AssetName
        Write-Info "Downloading $AssetName..."
        Invoke-WebRequest -Uri "$baseUrl/$AssetName" -OutFile $dest -UseBasicParsing
        $actual = (Get-FileHash -Path $dest -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "SHA-256 verification FAILED for $AssetName! Expected $expected, got $actual."
        }
        Write-Info "Verified SHA-256 for ${AssetName}: $actual"
        return $dest
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null

    if (-not $McpOnly) {
        $exeSrc = Download-VerifiedAsset "HyperCord-win-x64.exe"
        $exeDst = Join-Path $InstallDir "HyperCord.exe"
        try {
            Copy-Item -Path $exeSrc -Destination $exeDst -Force
        } catch {
            throw "Could not overwrite '$exeDst'. Please close running HyperCord Desktop (including system tray) and re-run installer. Details: $_"
        }

        try {
            $wsh = New-Object -ComObject WScript.Shell
            $startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\HyperCord.lnk"
            $lnk = $wsh.CreateShortcut($startMenu)
            $lnk.TargetPath = $exeDst
            $lnk.WorkingDirectory = $InstallDir
            $lnk.Description = "HyperCord E2EE Messenger"
            $lnk.Save()
        } catch {
            Write-Warning "Could not create Start Menu shortcut: $_"
        }
        Write-Info "Installed HyperCord Desktop to $exeDst"
    }

    if ($Mcp -or $McpOnly) {
        $mcpSrc = Download-VerifiedAsset "hypercord-mcp-windows-amd64.exe"
        $mcpDst = Join-Path $InstallDir "hypercord-mcp.exe"
        Copy-Item -Path $mcpSrc -Destination $mcpDst -Force
        Write-Info "Installed hypercord-mcp CLI to $mcpDst"
        if (($env:PATH -split ';') -notcontains $InstallDir) {
            Write-Info "Tip: add '$InstallDir' to your User PATH to run 'hypercord-mcp' directly from any terminal."
        }
    }

    Write-Info "Done! HyperCord $Version installed cleanly."
} finally {
    Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
