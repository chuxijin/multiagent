param(
    [string]$Version = "dev"
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot
$stageDir = Join-Path $repoRoot "dist\mcg-windows"
$zipPath = Join-Path $repoRoot "dist\Multiagent-Windows-x64.zip"

New-Item -ItemType Directory -Path $stageDir -Force | Out-Null

$ldflags = "-s -w -X main.Version=$Version -X main.ProductName=Multiagent -X main.ProductCode=MCG"
$previousGoos = $env:GOOS
$previousGoarch = $env:GOARCH
$previousCgo = $env:CGO_ENABLED
Push-Location $repoRoot
try {
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $env:CGO_ENABLED = "0"
    go build -trimpath -ldflags $ldflags -o (Join-Path $stageDir "mcg.exe") ./cmd/gateway
    if ($LASTEXITCODE -ne 0) { throw "MCG Windows build failed with exit code $LASTEXITCODE" }
} finally {
    if ($null -eq $previousGoos) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $previousGoos }
    if ($null -eq $previousGoarch) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $previousGoarch }
    if ($null -eq $previousCgo) { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $previousCgo }
    Pop-Location
}

Copy-Item -LiteralPath (Join-Path $PSScriptRoot "Start-MCG.ps1") -Destination $stageDir -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot "Install-MCG.ps1") -Destination $stageDir -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot "MCG.env.example") -Destination $stageDir -Force
@"
Multiagent (MCG) for Windows x64
Version: $Version

Install: run Install-MCG.ps1 from PowerShell.
Start: use the Multiagent shortcut, or run Start-MCG.ps1.
Configure: edit %USERPROFILE%\.multiagent\.env after the first start.

MCG stores configuration and data in %USERPROFILE%\.multiagent.
It does not modify the existing MGY installation or its %USERPROFILE%\.multigravity data.
MGY self-update is disabled in this build to prevent cross-installing MGY over MCG.
To update MCG, install a newer MCG package over this installation; existing data is retained.
"@ | Set-Content -LiteralPath (Join-Path $stageDir "README.txt") -Encoding UTF8

New-Item -ItemType Directory -Path (Split-Path -Parent $zipPath) -Force | Out-Null
Compress-Archive -Path (Join-Path $stageDir "*") -DestinationPath $zipPath -Force
Write-Host "Package created: $zipPath"
