//go:build windows

package proxy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func verifyOpenCodeDesktopInstaller(ctx context.Context, installerPath string) error {
	if _, err := os.Stat(installerPath); err != nil {
		return fmt.Errorf("找不到已下载的 OpenCode 安装程序：%w", err)
	}
	const script = `$ErrorActionPreference='Stop'; ` +
		`$modulePaths=@(` +
		`(Join-Path $PSHOME 'Modules'),` +
		`(Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\Modules'),` +
		`(Join-Path $env:WINDIR 'SysWOW64\WindowsPowerShell\v1.0\Modules'),` +
		`(Join-Path $env:ProgramFiles 'WindowsPowerShell\Modules'),` +
		`${env:ProgramFiles(x86)} + '\WindowsPowerShell\Modules'` +
		`) | Where-Object { $_ -and (Test-Path $_) }; ` +
		`$env:PSModulePath=(($modulePaths + ($env:PSModulePath -split ';')) | ` +
		`Where-Object { $_ -and (Test-Path $_) } | Select-Object -Unique) -join ';'; ` +
		`Import-Module Microsoft.PowerShell.Security -ErrorAction Stop; ` +
		`$signature=Get-AuthenticodeSignature -LiteralPath $env:MCG_OPENCODE_INSTALLER; ` +
		`if($signature.Status -ne 'Valid'){throw '签名无效'}; ` +
		`if($signature.SignerCertificate.Subject -notmatch '(?i)Anomaly Innovations'){throw '发布者不匹配'}; ` +
		`[Console]::Out.WriteLine($signature.SignerCertificate.Subject)`
	env := append(os.Environ(), "MCG_OPENCODE_INSTALLER="+installerPath)
	executables := []string{"powershell.exe"}
	if pwsh, lookErr := exec.LookPath("pwsh.exe"); lookErr == nil && filepath.Clean(pwsh) != filepath.Clean(executables[0]) {
		executables = append(executables, pwsh)
	}
	var failures []string
	for _, executable := range executables {
		cmd := exec.CommandContext(ctx, executable, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err == nil {
			if strings.Contains(strings.ToLower(string(out)), "anomaly innovations") {
				return nil
			}
			return fmt.Errorf("OpenCode 安装程序签名发布者不匹配")
		}
		failures = append(failures, fmt.Sprintf("%s: %s", executable, strings.TrimSpace(string(out))))
	}
	return fmt.Errorf("OpenCode 安装程序签名校验失败：%s", strings.Join(failures, " | "))
}

func launchOpenCodeDesktopInstaller(installerPath string) error {
	cmd := exec.Command(installerPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法在电脑上启动 OpenCode 安装程序：%w", err)
	}
	_ = cmd.Process.Release()
	return nil
}
