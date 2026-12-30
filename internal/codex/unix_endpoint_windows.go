//go:build windows

package codex

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

func unixSocketEndpoint(path string) *EndpointInfo {
	return &EndpointInfo{URL: "ws://localhost/", SocketPath: path}
}

func defaultCLIEndpoint() (*EndpointInfo, error) {
	cliPath, err := resolveWindowsCodexCLI()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("reserve local Codex CLI app-server port: %w", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return nil, fmt.Errorf("release local Codex CLI app-server port: %w", err)
	}
	return &EndpointInfo{URL: "ws://" + address, CLIPath: cliPath, Source: "mcg-managed-cli", Port: listenerPort(address), ManagedCLI: true}, nil
}

func resolveWindowsCodexCLI() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH")); configured != "" {
		resolved, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("locate configured Codex CLI %q: %w", configured, err)
		}
		return resolved, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'; $pkg=Get-AppxPackage -Name OpenAI.Codex | Sort-Object Version -Descending | Select-Object -First 1; if(-not $pkg){throw 'Codex Desktop/CLI is not installed'}; $exe=Join-Path $pkg.InstallLocation 'app\resources\codex.exe'; if(-not (Test-Path -LiteralPath $exe)){throw 'Codex CLI executable was not found'}; [Console]::Out.Write($exe)`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve installed Codex CLI: %w", err)
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return "", fmt.Errorf("installed Codex CLI path is empty")
	}
	return path, nil
}

func listenerPort(address string) int {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0
	}
	var n int
	_, _ = fmt.Sscan(port, &n)
	return n
}
