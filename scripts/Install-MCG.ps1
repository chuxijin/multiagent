$ErrorActionPreference = "Stop"

$sourceDir = $PSScriptRoot
$binary = Join-Path $sourceDir "mcg.exe"
$launcher = Join-Path $sourceDir "Start-MCG.ps1"
$envTemplate = Join-Path $sourceDir "MCG.env.example"
if (-not (Test-Path -LiteralPath $binary -PathType Leaf) -or
    -not (Test-Path -LiteralPath $launcher -PathType Leaf) -or
    -not (Test-Path -LiteralPath $envTemplate -PathType Leaf)) {
    throw "Run Install-MCG.ps1 from the extracted MCG package folder."
}

$installDir = Join-Path $env:LOCALAPPDATA "Programs\Multiagent"
New-Item -ItemType Directory -Path $installDir -Force | Out-Null
Copy-Item -LiteralPath $binary -Destination (Join-Path $installDir "mcg.exe") -Force
Copy-Item -LiteralPath $launcher -Destination (Join-Path $installDir "Start-MCG.ps1") -Force
Copy-Item -LiteralPath $envTemplate -Destination (Join-Path $installDir "MCG.env.example") -Force

$startMenu = [Environment]::GetFolderPath("Programs")
$shortcutPath = Join-Path $startMenu "Multiagent.lnk"
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($shortcutPath)
$shortcut.TargetPath = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
$shortcut.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$(Join-Path $installDir 'Start-MCG.ps1')`""
$shortcut.WorkingDirectory = $installDir
$shortcut.Description = "Multiagent Gateway (MCG)"
$shortcut.IconLocation = "$(Join-Path $installDir 'mcg.exe'),0"
$shortcut.Save()

Write-Host "Multiagent (MCG) installed to $installDir"
Write-Host "Start Menu shortcut: $shortcutPath"
Write-Host "Configuration and data: $(Join-Path $HOME '.multiagent')"
