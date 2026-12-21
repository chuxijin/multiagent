//go:build windows

package proxy

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func desktopEngineLaunchSupported(engine, installedVersion string) bool {
	return installedVersion != "" && (engine == "codex" || engine == "opencode")
}

func launchDesktopEngine(engine string) error {
	switch engine {
	case "codex":
		if err := launchWindowsCodexAppServer(); err != nil {
			return err
		}
		return launchWindowsStoreDesktop("OpenAI.Codex")
	case "opencode":
		return launchWindowsDesktopExecutable(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "ai.opencode.desktop", "opencode-desktop.exe"))
	default:
		return fmt.Errorf("unsupported desktop engine %q", engine)
	}
}

func launchWindowsCodexAppServer() error {
	listenURL := strings.TrimSpace(os.Getenv("MCODEX_DESKTOP_APP_SERVER_URL"))
	pinnedEndpoint := listenURL != ""
	if !pinnedEndpoint {
		listenURL = strings.TrimSpace(os.Getenv("CODEX_APP_SERVER_WS_URL"))
	}
	if listenURL == "" {
		listenURL = "ws://127.0.0.1:13887"
	}
	listenURL, alreadyRunning, err := resolveCodexAppServerURL(listenURL, pinnedEndpoint)
	if err != nil {
		return err
	}
	if err := os.Setenv("CODEX_APP_SERVER_WS_URL", listenURL); err != nil {
		return fmt.Errorf("could not update Codex app-server endpoint: %w", err)
	}
	if alreadyRunning {
		getCodexClient().ForceReconnect()
		return nil
	}

	u, err := url.Parse(listenURL)
	if err != nil {
		return fmt.Errorf("invalid resolved Codex app-server URL: %w", err)
	}
	host := strings.Trim(strings.ToLower(u.Hostname()), "[]")
	portText := u.Port()
	address := net.JoinHostPort(host, portText)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'; [Environment]::SetEnvironmentVariable('CODEX_APP_SERVER_WS_URL',$env:MCG_CODEX_WS_URL,'User'); $pkg=Get-AppxPackage -Name $env:MCG_CODEX_PACKAGE | Sort-Object Version -Descending | Select-Object -First 1; if(-not $pkg){throw 'Codex Desktop is not installed for this user'}; $exe=Join-Path $pkg.InstallLocation 'app\resources\codex.exe'; if(-not (Test-Path -LiteralPath $exe)){throw 'Codex app-server executable was not found'}; $p=Start-Process -FilePath $exe -ArgumentList @('app-server','--listen',$env:MCG_CODEX_WS_URL) -WindowStyle Hidden -PassThru; if(-not $p){throw 'Codex app-server process did not start'}; [Console]::Out.Write($p.Id)`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "MCG_CODEX_PACKAGE=OpenAI.Codex", "MCG_CODEX_WS_URL="+listenURL)
	output, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("could not start Codex app-server: %s", detail)
	}
	if err := waitForTCPListener(ctx, address); err != nil {
		return fmt.Errorf("Codex app-server did not start listening: %w", err)
	}
	getCodexClient().ForceReconnect()
	return nil
}

func resolveCodexAppServerURL(rawURL string, pinned bool) (string, bool, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "ws" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false, fmt.Errorf("Codex app-server URL must be a local ws:// address")
	}
	host := strings.Trim(strings.ToLower(u.Hostname()), "[]")
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", false, fmt.Errorf("refusing to start Codex app-server on a non-loopback address")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", false, fmt.Errorf("Codex app-server URL must specify a valid TCP port")
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if codexAppServerAcceptsWebSocket(u.String()) {
		return u.String(), true, nil
	}
	listener, err := net.Listen("tcp", address)
	if err == nil {
		_ = listener.Close()
		return u.String(), false, nil
	}
	if pinned {
		return "", false, fmt.Errorf("configured Codex app-server endpoint %s is unavailable: %w", address, err)
	}
	listener, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", false, fmt.Errorf("could not select an available local Codex app-server port: %w", err)
	}
	selectedAddress := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return "", false, fmt.Errorf("could not release selected Codex app-server port: %w", err)
	}
	u.Host = selectedAddress
	return u.String(), false, nil
}

func codexAppServerAcceptsWebSocket(endpoint string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	dialer := websocket.Dialer{HandshakeTimeout: 500 * time.Millisecond}
	conn, _, err := dialer.DialContext(ctx, endpoint, nil)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func launchWindowsDesktopExecutable(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("desktop application executable is unavailable: %w", err)
	}
	cmd := exec.Command(path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start desktop application: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func launchWindowsStoreDesktop(packageName string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'; $pkg=Get-AppxPackage -Name $env:MCG_DESKTOP_PACKAGE | Sort-Object Version -Descending | Select-Object -First 1; if(-not $pkg){throw 'Store application is not installed'}; $app=(Get-AppxPackageManifest -Package $pkg.PackageFullName).Package.Applications.Application | Where-Object { $_.Id -eq 'App' } | Select-Object -First 1; if(-not $app){throw 'Store application has no registered app entry'}; $exe=Join-Path $pkg.InstallLocation $app.Executable; if(-not (Test-Path -LiteralPath $exe)){throw 'Store application executable was not found'}; $p=Start-Process -FilePath $exe -PassThru; if(-not $p){throw 'Store application did not start'}; [Console]::Out.Write($p.Id)`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "MCG_DESKTOP_PACKAGE="+packageName, "CODEX_APP_SERVER_WS_URL="+os.Getenv("CODEX_APP_SERVER_WS_URL"))
	output, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("could not start Store desktop application: %s", detail)
	}
	return nil
}
