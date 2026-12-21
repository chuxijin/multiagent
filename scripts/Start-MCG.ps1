param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$GatewayArgs
)

$ErrorActionPreference = "Stop"
$binary = Join-Path $PSScriptRoot "mcg.exe"
if (-not (Test-Path -LiteralPath $binary -PathType Leaf)) {
    throw "mcg.exe is missing from the MCG install directory: $PSScriptRoot"
}

# Keep MCG independent from the mature MGY installation and its configuration.
$dataDir = Join-Path $HOME ".multiagent"
New-Item -ItemType Directory -Path $dataDir -Force | Out-Null
$envFile = Join-Path $dataDir ".env"
$envTemplate = Join-Path $PSScriptRoot "MCG.env.example"
if (-not (Test-Path -LiteralPath $envFile) -and (Test-Path -LiteralPath $envTemplate)) {
    Copy-Item -LiteralPath $envTemplate -Destination $envFile
    Write-Host "Created MCG configuration: $envFile"
    Write-Host "Add your private relay token there before pairing over the public relay."
}
$env:MULTIGRAVITY_DATA_DIR = $dataDir
$env:MULTIGRAVITY_UPDATE_CHECK = "0"
# Scheduled tasks can inherit a stale environment block from the logon session.
# Read the shared Codex endpoint from the current user profile on every launch.
$codexAppServerUrl = [Environment]::GetEnvironmentVariable("CODEX_APP_SERVER_WS_URL", "User")
if (-not [string]::IsNullOrWhiteSpace($codexAppServerUrl)) {
    $env:CODEX_APP_SERVER_WS_URL = $codexAppServerUrl.Trim()
}
# Follow OpenCode Desktop's registered background service (dynamic URL and auth).
$env:OPENCODE_SERVER_MODE = "desktop"

& $binary @GatewayArgs
exit $LASTEXITCODE
