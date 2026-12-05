[CmdletBinding()]
param(
  [string]$DeployHost = "gazenwagen.nexxrt.com",
  [string]$SshUser = "hcadmin",
  [string]$RemoteStagingDir = "/opt/hypercord-staging/web",
  [string]$StagingUrl = "https://gazenwagen.nexxrt.com",
  [switch]$SkipBuild
)

$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
$webDir = Join-Path $repoRoot "web"
$outDir = Join-Path $webDir "out"

if (-not $SkipBuild) {
  $nodeBin = "C:\Users\admin\tools\node"
  if (Test-Path $nodeBin) {
    $env:PATH = "$nodeBin;" + $env:PATH
  }
  $npmCmd = if (Test-Path "$nodeBin\npm.cmd") { "$nodeBin\npm.cmd" } else { "npm" }
  Write-Host "[staging-deploy] Building web static export..."
  Push-Location $webDir
  try {
    & $npmCmd run typecheck
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    & $npmCmd run build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  } finally {
    Pop-Location
  }
}

if (-not (Test-Path (Join-Path $outDir "index.html"))) {
  throw "Missing static export at $outDir\index.html"
}

$tarPath = Join-Path $env:TEMP ("hypercord-staging-web-" + [guid]::NewGuid().ToString("N") + ".tar.gz")
$remoteTmpTar = "/tmp/hypercord-staging-web-" + [guid]::NewGuid().ToString("N") + ".tar.gz"
$remoteTmpDir = "/opt/hypercord-staging/.web_next_" + [guid]::NewGuid().ToString("N")

try {
  Write-Host "[staging-deploy] Packaging $outDir..."
  tar -czf $tarPath -C $outDir .
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[staging-deploy] Uploading to ${SshUser}@${DeployHost}..."
  scp -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 $tarPath "${SshUser}@${DeployHost}:${remoteTmpTar}"
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  $swapScript = @"
set -euo pipefail
trap 'rm -rf "$remoteTmpTar" "$remoteTmpDir"' EXIT
mkdir -p "$remoteTmpDir"
tar -xzf "$remoteTmpTar" -C "$remoteTmpDir"
chmod -R a+rX "$remoteTmpDir"
rm -rf "${RemoteStagingDir}.prev"
if [ -d "$RemoteStagingDir" ]; then
  mv "$RemoteStagingDir" "${RemoteStagingDir}.prev"
fi
mv "$remoteTmpDir" "$RemoteStagingDir"
rm -rf "${RemoteStagingDir}.prev"
rm -f "$remoteTmpTar"
ls -la "$RemoteStagingDir/index.html"
"@ -replace "`r`n", "`n"
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($swapScript))
  ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 "${SshUser}@${DeployHost}" "echo '$b64' | base64 -d | bash -s"
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[staging-deploy] Verifying $StagingUrl..."
  $rootResp = Invoke-WebRequest -Uri "$StagingUrl/" -UseBasicParsing -TimeoutSec 30
  $healthResp = Invoke-WebRequest -Uri "$StagingUrl/healthz" -UseBasicParsing -TimeoutSec 30
  Write-Host ("[staging-deploy] OK: /=" + $rootResp.StatusCode + " (" + $rootResp.RawContentLength + " bytes), /healthz=" + $healthResp.StatusCode + " " + $healthResp.Content)
} finally {
  Remove-Item -Force -ErrorAction SilentlyContinue $tarPath
}
