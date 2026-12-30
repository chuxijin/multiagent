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
	"syscall"
	"time"

	"antigravity-mobile/internal/config"
	"github.com/gorilla/websocket"
)

func desktopEngineLaunchSupported(engine, installedVersion string) bool {
	return installedVersion != "" && (engine == "codex" || engine == "opencode")
}

func launchDesktopEngine(engine string) error {
	switch engine {
	case "codex":
		if codexMode() == "cli" {
			client := getCodexClient()
			client.ForceReconnect()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			return client.WaitReady(ctx)
		}
		return launchWindowsSharedCodexDesktop()
	case "opencode":
		return launchWindowsDesktopExecutable(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "ai.opencode.desktop", "opencode-desktop.exe"))
	default:
		return fmt.Errorf("unsupported desktop engine %q", engine)
	}
}

func codexMode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("MCODEX_CODEX_MODE")))
	switch mode {
	case "desktop", "cli":
		return mode
	default:
		return "auto"
	}
}

func launchWindowsCodexAppServer() error {
	return fmt.Errorf("direct Codex app-server launch is disabled; use the shared Desktop bridge")
}

func launchWindowsSharedCodexDesktop() error {
	if windowsCodexDesktopRunning() {
		client := getCodexClient()
		client.ForceReconnect()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return client.WaitReady(ctx)
	}
	mcgPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve MCG executable: %w", err)
	}
	runtimeDir := filepath.Join(config.GetDataDir(), "codex", "run")
	if err := os.MkdirAll(runtimeDir, 0700); err != nil {
		return fmt.Errorf("could not prepare Codex bridge runtime directory: %w", err)
	}
	if err := os.Setenv("MCODEX_CODEX_RUNTIME_DIR", runtimeDir); err != nil {
		return err
	}
	// A user-level CODEX_APP_SERVER_WS_URL may point at an older standalone
	// daemon. Shared mode must select the socket created by this launch.
	for _, name := range []string{"MCODEX_DESKTOP_APP_SERVER_URL", "CODEX_APP_SERVER_WS_URL", "MCODEX_CODEX_APP_SERVER_SOCKET"} {
		_ = os.Unsetenv(name)
	}
	getCodexClient().ForceReconnect()
	return launchWindowsStoreDesktopWithBridge("OpenAI.Codex", mcgPath, runtimeDir)
}

func windowsCodexDesktopRunning() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const script = `$ProgressPreference='SilentlyContinue'; $rows=Get-CimInstance Win32_Process -Filter "Name='ChatGPT.exe'"; foreach($row in $rows){ if($row.ExecutablePath -and $row.ExecutablePath -match '\\WindowsApps\\OpenAI\.Codex_'){ [Console]::Out.Write('1'); break } }`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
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
	return launchWindowsStoreDesktopWithBridge(packageName, "", "")
}

func launchWindowsStoreDesktopWithBridge(packageName, bridge, runtimeDir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'; $pkg=Get-AppxPackage -Name $env:MCG_DESKTOP_PACKAGE | Sort-Object Version -Descending | Select-Object -First 1; if(-not $pkg){throw 'Store application is not installed'}; $app=(Get-AppxPackageManifest -Package $pkg.PackageFullName).Package.Applications.Application | Where-Object { $_.Id -eq 'App' } | Select-Object -First 1; if(-not $app){throw 'Store application has no registered app entry'}; $exe=Join-Path $pkg.InstallLocation $app.Executable; if(-not (Test-Path -LiteralPath $exe)){throw 'Store application executable was not found'}; $p=Start-Process -FilePath $exe -PassThru; if(-not $p){throw 'Store application did not start'}; [Console]::Out.Write($p.Id)`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	if bridge != "" {
		cmd.Env = filteredWindowsDesktopEnvironment(
			"MCG_DESKTOP_PACKAGE="+packageName,
			"CODEX_CLI_PATH="+bridge,
			"CODEX_APP_SERVER_USE_LOCAL_DAEMON=1",
			"MCODEX_CODEX_RUNTIME_DIR="+runtimeDir,
			"MCODEX_CODEX_BRIDGE=1",
		)
	} else {
		cmd.Env = append(os.Environ(), "MCG_DESKTOP_PACKAGE="+packageName)
	}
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

func filteredWindowsDesktopEnvironment(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch strings.ToUpper(key) {
		case "CODEX_CLI_PATH", "CODEX_APP_SERVER_WS_URL", "CODEX_APP_SERVER_USE_LOCAL_DAEMON", "CODEX_APP_RUNTIME_CLI_PATH", "MCODEX_CODEX_RUNTIME_DIR", "MCODEX_CODEX_BRIDGE":
			continue
		}
		env = append(env, value)
	}
	return append(env, extra...)
}
