package proxy

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var installedDesktopVersions struct {
	sync.Mutex
	values map[string]string
	at     time.Time
}

// Read application metadata, never a similarly named CLI on PATH. In particular,
// Codex's Store package version identifies Desktop, not its bundled app-server.
func readInstalledDesktopVersions(ctx context.Context) map[string]string {
	installedDesktopVersions.Lock()
	defer installedDesktopVersions.Unlock()
	if time.Since(installedDesktopVersions.at) < 30*time.Second {
		return installedDesktopVersions.values
	}
	script := `$ErrorActionPreference='SilentlyContinue'; [Console]::OutputEncoding=[System.Text.Encoding]::UTF8
$versions=@{}
$apps=@{antigravity=@('Antigravity',(Join-Path $env:LOCALAPPDATA 'Programs\antigravity\Antigravity.exe')); opencode=@('opencode-desktop',(Join-Path $env:LOCALAPPDATA 'Programs\ai.opencode.desktop\opencode-desktop.exe'))}
foreach($key in $apps.Keys) {
  $path=(Get-Process -Name $apps[$key][0] | Select-Object -First 1 -ExpandProperty Path)
  if(-not $path) { $path=$apps[$key][1] }
  if(Test-Path -LiteralPath $path) {
    $info=(Get-Item -LiteralPath $path).VersionInfo
    $version=$info.ProductVersion
    if(-not $version) { $version=$info.FileVersion }
    if($version) { $versions[$key]=$version }
  }
}
$opPath=$apps['opencode'][1]
$opDir=[System.IO.Path]::GetFullPath((Split-Path -Parent $opPath)).TrimEnd('\')
$uninstall=@('HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*','HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*','HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*')
$opEntry=Get-ItemProperty $uninstall -ErrorAction SilentlyContinue | Where-Object {
  $_.DisplayName -match 'OpenCode' -and (
    ($_.InstallLocation -and [System.IO.Path]::GetFullPath($_.InstallLocation).TrimEnd('\') -eq $opDir) -or
    ($_.UninstallString -and $_.UninstallString -like "*$opDir*") -or
    ($_.DisplayIcon -and $_.DisplayIcon -like "*$opPath*")
  )
} | Select-Object -First 1
if($opEntry.DisplayVersion) { $versions.opencode=$opEntry.DisplayVersion }
$codex=Get-AppxPackage -Name OpenAI.Codex | Sort-Object Version -Descending | Select-Object -First 1
if($codex) { $versions.codex=$codex.Version.ToString() }
$versions | ConvertTo-Json -Compress`
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err == nil {
		var values map[string]string
		if json.Unmarshal([]byte(strings.TrimPrefix(string(out), "\ufeff")), &values) == nil {
			installedDesktopVersions.values = values
			installedDesktopVersions.at = time.Now()
		}
	}
	return installedDesktopVersions.values
}
